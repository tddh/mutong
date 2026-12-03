package controllers

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gitee.com/tddh/mutong/config"
	diagModel "gitee.com/tddh/mutong/models/diagnosis"
	exModel "gitee.com/tddh/mutong/models/executor"
	diagEngine "gitee.com/tddh/mutong/services/diagnosis"
	executorpkg "gitee.com/tddh/mutong/services/executor"
)

// ExecutorController exposes endpoints to drive the K8s executor
type ExecutorController struct {
	logger *zap.Logger
	exec   *executorpkg.K8sExecutor
	cfg    *config.Config
	engine *diagEngine.Engine

	approvalMu sync.Mutex // 审批读-改-执串行化，防并发双执行
}

func NewExecutorController(logger *zap.Logger, exec *executorpkg.K8sExecutor, cfg *config.Config, diagEng *diagEngine.Engine) *ExecutorController {
	return &ExecutorController{logger: logger, exec: exec, cfg: cfg, engine: diagEng}
}

// SetDiagnosisEngine wires the diagnosis engine after initialization
func (c *ExecutorController) SetDiagnosisEngine(engine *diagEngine.Engine) {
	c.engine = engine
}

func (c *ExecutorController) RegisterRoutes(app *gin.Engine) {
	api := app.Group("/api/v1/executor")
	api.GET("/status", c.status)
	api.GET("/audit", c.auditLogs)
	api.POST("/execute", c.execute)
	api.POST("/toggle", c.toggleAutoMode)
	api.POST("/diagnose-and-execute", c.diagnoseAndExecute)
	api.POST("/audit/:id/approve", c.approveAudit)
}

// requireAdminKey checks for admin-level authorization for dangerous operations
// (executor writes/approvals, inspection command-type rules). When MUTONG_ADMIN_KEY
// is set, the X-Admin-Key header must match it (constant-time); otherwise the
// caller must hold the admin role. Defense-in-depth on top of Casbin.
func requireAdminKey(ctx *gin.Context) bool {
	adminKey := os.Getenv("MUTONG_ADMIN_KEY")
	if adminKey == "" {
		// No shared key configured: fall back to role-based authorization.
		// Casbin grants execute to both operator and admin; this check is
		// deliberately stricter and requires the admin role.
		if GetUserRole(ctx) == "admin" {
			return true
		}
		ctx.JSON(http.StatusForbidden, gin.H{
			"error": "admin role required (MUTONG_ADMIN_KEY is not configured)",
		})
		return false
	}
	token := ctx.GetHeader("X-Admin-Key")
	if subtle.ConstantTimeCompare([]byte(token), []byte(adminKey)) == 1 {
		return true
	}
	ctx.JSON(http.StatusForbidden, gin.H{"error": "admin key required for this operation"})
	return false
}

// execute submits an ExecutionPlan for the executor
func (c *ExecutorController) execute(ctx *gin.Context) {
	if !requireAdminKey(ctx) {
		return
	}
	var plan exModel.ExecutionPlan
	if err := ctx.ShouldBindJSON(&plan); err != nil {
		c.logger.Warn("Invalid execution plan payload", zap.Error(err))
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request payload"})
		return
	}
	res, err := c.exec.Execute(ctx.Request.Context(), plan)
	if err != nil {
		c.logger.Error("Executor execution failed", zap.Error(err))
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "execution failed"})
		return
	}
	ctx.JSON(http.StatusOK, res)
}

// approveAudit 批准某条待审批的执行计划并立即执行
// POST /api/v1/executor/audit/:id/approve
func (c *ExecutorController) approveAudit(ctx *gin.Context) {
	if !requireAdminKey(ctx) {
		return
	}
	id := ctx.Param("id")
	if id == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "audit id is required"})
		return
	}

	c.approvalMu.Lock()
	defer c.approvalMu.Unlock()

	// 内存存储 ID 为 audit-<uuid>，PG 存储为 audit-<数字>：先按原始 ID 查，
	// 失败再按数字主键查，兼容两种存储
	auditLog, err := c.exec.GetAuditLogByID(id)
	if err != nil {
		if numID, e2 := strconv.Atoi(strings.TrimPrefix(id, "audit-")); e2 == nil {
			auditLog, err = c.exec.GetAuditLogByID(strconv.Itoa(numID))
		}
	}
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "audit log not found: " + id})
		return
	}
	if auditLog.Result.Success {
		ctx.JSON(http.StatusConflict, gin.H{"error": "该计划已执行成功，无需审批"})
		return
	}
	// 告警已恢复时待审批计划被作废（cancelled: 前缀）：基于过期上下文，不得再执行
	if strings.HasPrefix(auditLog.Result.Message, "cancelled:") {
		ctx.JSON(http.StatusConflict, gin.H{"error": "该计划已作废（告警已恢复），不可审批执行"})
		return
	}
	if auditLog.ApprovedBy != "" {
		ctx.JSON(http.StatusConflict, gin.H{"error": "该计划已被审批: " + auditLog.ApprovedBy})
		return
	}

	approver := ctx.GetString("username")
	if approver == "" {
		approver = GetUserUUID(ctx)
	}
	if approver == "" {
		if uid, ok := GetUserID(ctx); ok {
			approver = fmt.Sprintf("user-%d", uid)
		} else {
			approver = "unknown"
		}
	}

	plan := auditLog.Plan
	plan.ApprovedBy = approver
	c.logger.Info("Execution plan approved",
		zap.String("audit_id", id),
		zap.String("plan_id", plan.ID),
		zap.String("action", string(plan.Action)),
		zap.String("target", plan.Target),
		zap.String("approved_by", approver))

	// 执行前原子占位：跨副本并发审批只有一个能成功（PG 条件更新 / 内存锁内检查）
	if reserveErr := c.exec.ReserveAuditApproval(id, approver); reserveErr != nil {
		ctx.JSON(http.StatusConflict, gin.H{"error": "该计划已被审批: " + reserveErr.Error()})
		return
	}

	res, execErr := c.exec.Execute(ctx.Request.Context(), plan)
	if execErr != nil {
		// 执行层业务拒绝（护栏、K8s 拒绝等）：作为执行结果返回，不是接口错误
		c.logger.Warn("Approved plan execution rejected", zap.Error(execErr), zap.String("plan_id", plan.ID))
		res = &exModel.ExecutionResult{Success: false, Message: "执行被拒绝，详见执行审计日志", Timestamp: time.Now()}
	}
	// 同步回写原记录审批态：重复审批将命中 ApprovedBy 冲突，而非再次执行
	if markErr := c.exec.MarkAuditApproved(id, approver, res.Success, res.Message); markErr != nil {
		c.logger.Error("Failed to mark audit approved", zap.String("audit_id", id), zap.Error(markErr))
	}
	ctx.JSON(http.StatusOK, res)
}

// status returns executor status information
func (c *ExecutorController) status(ctx *gin.Context) {
	enabled := false
	auditLogType := "memory"
	if c.cfg != nil {
		enabled = c.cfg.GetExecutorConf().Enabled
		auditLogType = c.cfg.GetExecutorConf().AuditLog.Type
		if auditLogType == "" {
			auditLogType = "memory"
		}
	}
	autoMode := c.exec.IsAutoMode()
	count, _ := c.exec.CountAuditLogs(ctx.Request.Context(), map[string]string{})
	ctx.JSON(http.StatusOK, gin.H{
		"enabled":       enabled,
		"autoMode":      autoMode,
		"auditLogCount": count,
		"auditLogType":  auditLogType,
	})
}

// auditLogs returns audit logs with optional filters
func (c *ExecutorController) auditLogs(ctx *gin.Context) {
	filters := map[string]string{}
	if v := ctx.Query("fingerprint"); v != "" {
		filters["fingerprint"] = v
	}
	if v := ctx.Query("action"); v != "" {
		filters["action"] = v
	}
	if v := ctx.Query("namespace"); v != "" {
		filters["namespace"] = v
	}
	if v := ctx.Query("autoExecuted"); v != "" {
		filters["autoExecuted"] = v
	}
	logs, err := c.exec.GetAuditLogs(ctx.Request.Context(), filters)
	if err != nil {
		c.logger.Error("Failed to fetch audit logs", zap.Error(err))
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch audit logs"})
		return
	}
	ctx.JSON(http.StatusOK, logs)
}

// toggleAutoMode toggles the executor's auto mode
func (c *ExecutorController) toggleAutoMode(ctx *gin.Context) {
	if !requireAdminKey(ctx) {
		return
	}
	var payload struct {
		AutoMode bool `json:"autoMode"`
	}
	if err := ctx.ShouldBindJSON(&payload); err != nil {
		c.logger.Warn("Invalid auto mode payload", zap.Error(err))
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request payload"})
		return
	}
	c.exec.SetAutoMode(payload.AutoMode)
	ctx.JSON(http.StatusOK, gin.H{"autoMode": payload.AutoMode})
}

// diagnoseAndExecute runs a diagnosis request, creates an execution plan and
// optionally executes it via the embedded executor.
func (c *ExecutorController) diagnoseAndExecute(ctx *gin.Context) {
	if !requireAdminKey(ctx) {
		return
	}
	if !c.cfg.GetExecutorConf().Enabled {
		ctx.JSON(http.StatusForbidden, gin.H{"error": "executor is not enabled"})
		return
	}

	var req diagModel.DiagnosisRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.logger.Warn("Invalid diagnosis request payload", zap.Error(err))
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request payload"})
		return
	}

	// ensure we have a diagnosis engine
	if c.engine == nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "diagnosis engine not configured"})
		return
	}

	// Run diagnosis
	result, err := c.engine.Diagnose(ctx.Request.Context(), req)
	if err != nil {
		c.logger.Error("Diagnosis failed", zap.Error(err))
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "diagnosis failed"})
		return
	}

	bridge := executorpkg.NewRemediationBridge()
	plan, shouldAuto := bridge.CreatePlanFromDiagnosis(result, c.exec.IsAutoMode())
	var execRes *exModel.ExecutionResult
	if plan != nil && shouldAuto {
		execRes, err = bridge.ExecuteRemediation(ctx.Request.Context(), plan, c.exec)
		if err != nil {
			c.logger.Error("Auto remediation execution failed", zap.Error(err))
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": "remediation execution failed", "diagnosis": result})
			return
		}
	}

	ctx.JSON(http.StatusOK, gin.H{
		"diagnosis": result,
		"execution": execRes,
	})
}

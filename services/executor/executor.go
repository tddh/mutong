package executor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cfg "gitee.com/tddh/mutong/config"
	interfaces "gitee.com/tddh/mutong/interfaces"
	maudit "gitee.com/tddh/mutong/models/audit"
	ex "gitee.com/tddh/mutong/models/executor"
	audstore "gitee.com/tddh/mutong/services/audit"
	"github.com/google/uuid"
	"go.uber.org/zap"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

type K8sExecutor struct {
	logger       interfaces.Logger
	k8sClient    kubernetes.Interface
	cfg          *cfg.Config
	auditStore   AuditLogStore
	opAuditStore audstore.OperationAuditStore
	alertReader  AlertStatusReader // 可选：执行后回查触发告警是否仍 firing（就绪≠根因消除）
	autoMode     atomic.Bool
	coolDowns    sync.Map // map[string]time.Time — key: "restart:<ns>:<name>"
	// knownGood 记录每个 Deployment "最近一次观测到健康"的 PodTemplate JSON，
	// key: "<ns>/<name>"。验证失败自动回滚时优先回滚到它，而非可能是坏状态的变更前快照。
	knownGood sync.Map
	stopCh    chan struct{}
}

// AlertStatusReader 只读告警状态，用于执行后验证回查根因是否消除（可选注入，nil 时跳过回查）。
type AlertStatusReader interface {
	IsAlertFiring(ctx context.Context, fingerprint string) bool
}

// AlertReaderFunc 把普通函数适配成 AlertStatusReader。
type AlertReaderFunc func(ctx context.Context, fingerprint string) bool

func (f AlertReaderFunc) IsAlertFiring(ctx context.Context, fingerprint string) bool {
	return f(ctx, fingerprint)
}

// SetAlertStatusReader 注入告警状态读取器（可选；nil 时验证仅做就绪检查，向后兼容）。
func (e *K8sExecutor) SetAlertStatusReader(r AlertStatusReader) {
	e.alertReader = r
}

// memory-based in-memory store implementation
type memoryAuditStore struct {
	mu   sync.RWMutex
	logs []ex.AuditLog
}

func newMemoryAuditStore() AuditLogStore {
	return &memoryAuditStore{logs: make([]ex.AuditLog, 0)}
}

func (m *memoryAuditStore) Save(log ex.AuditLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = append(m.logs, log)
	return nil
}

func (m *memoryAuditStore) List(filters map[string]string) ([]ex.AuditLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ex.AuditLog, 0, len(m.logs))
	for _, a := range m.logs {
		if len(filters) == 0 || matchesAuditLog(a, filters) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memoryAuditStore) Count(filters map[string]string) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var n int64
	for _, a := range m.logs {
		if len(filters) == 0 || matchesAuditLog(a, filters) {
			n++
		}
	}
	return n, nil
}

func (m *memoryAuditStore) CountPending() (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var n int64
	for _, a := range m.logs {
		if isPendingAudit(a) {
			n++
		}
	}
	return n, nil
}

// isPendingAudit 待审批判定：未审批、未自动执行、未成功、未作废
func isPendingAudit(a ex.AuditLog) bool {
	return a.ApprovedBy == "" && !a.AutoExecuted && !a.Result.Success &&
		!strings.HasPrefix(a.Result.Message, cancelledAuditPrefix)
}

func (m *memoryAuditStore) HasPendingPlan(fingerprint string, startsAt time.Time) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.logs {
		if a.Plan.Fingerprint != fingerprint || !isPendingAudit(a) {
			continue
		}
		if !startsAt.IsZero() && a.Timestamp.Before(startsAt) {
			continue
		}
		return true, nil
	}
	return false, nil
}

func (m *memoryAuditStore) CancelPendingPlans(fingerprint string, startsAt time.Time) error {
	if fingerprint == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.logs {
		a := &m.logs[i]
		if a.Plan.Fingerprint != fingerprint || !isPendingAudit(*a) {
			continue
		}
		if !startsAt.IsZero() && a.Timestamp.Before(startsAt) {
			continue
		}
		a.Result.Message = cancelledAuditPrefix + "alert resolved"
		a.Result.Success = false
	}
	return nil
}

func (m *memoryAuditStore) UpdateResult(planID string, success bool, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.logs {
		if m.logs[i].Plan.ID == planID {
			m.logs[i].Result.Success = success
			m.logs[i].Result.Message = message
			return nil
		}
	}
	return fmt.Errorf("audit log not found for plan: %s", planID)
}

func (m *memoryAuditStore) MarkApproved(id string, approver string, success bool, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.logs {
		if m.logs[i].ID == id {
			m.logs[i].ApprovedBy = approver
			m.logs[i].Result.Success = success
			m.logs[i].Result.Message = message
			return nil
		}
	}
	return fmt.Errorf("audit log not found: %s", id)
}

func (m *memoryAuditStore) ReserveApproval(id string, approver string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.logs {
		if m.logs[i].ID == id {
			if m.logs[i].ApprovedBy != "" {
				return fmt.Errorf("audit %s already approved", id)
			}
			m.logs[i].ApprovedBy = approver
			return nil
		}
	}
	return fmt.Errorf("audit log not found: %s", id)
}

// GetByID returns an audit log by its ID from the in-memory store
func (m *memoryAuditStore) GetByID(id string) (*ex.AuditLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.logs {
		if m.logs[i].ID == id {
			// return a copy to avoid aliasing
			log := m.logs[i]
			return &log, nil
		}
	}
	return nil, fmt.Errorf("audit log not found: %s", id)
}

func NewK8sExecutor(logger interfaces.Logger, k8sClient *kubernetes.Clientset, conf *cfg.Config) *K8sExecutor {
	// Initialize with in-memory default store; may be replaced with MySQL store below
	store := newMemoryAuditStore()
	if conf != nil {
		auditCfg := conf.GetExecutorConf().AuditLog
		if strings.ToLower(strings.TrimSpace(auditCfg.Type)) == "postgres" {
			if db := conf.GetConfigGormDB(); db != nil {
				if s, err := NewPostgresAuditStore(logger, db, auditCfg.Table); err == nil {
					store = s
				} else {
					logger.Warn("Failed to initialize PostgreSQL audit store, using in-memory storage", zap.Error(err))
				}
			}
		}
	}
	e := &K8sExecutor{
		logger:     logger,
		k8sClient:  k8sClient,
		cfg:        conf,
		auditStore: store,
		stopCh:     make(chan struct{}),
	}
	// typed-nil 防御：nil *Clientset 装入 Interface 字段后非 nil，会使下游判空守卫失效
	if k8sClient == nil {
		e.k8sClient = nil
	}
	if conf != nil {
		e.autoMode.Store(conf.GetExecutorConf().AutoMode)
		// 操作审计：只要数据库可用就接线，保证每个执行动作留痕
		if db := conf.GetConfigGormDB(); db != nil {
			table := conf.GetExecutorConf().AuditLog.OperationTable
			if table == "" {
				table = cfg.DefaultOperationAuditTable
			}
			if opStore, err := audstore.NewPostgresOperationAuditStore(db, table); err == nil {
				e.opAuditStore = opStore
			} else {
				logger.Warn("Failed to initialize operation audit store", zap.Error(err))
			}
		}
		e.logger.Info("Executor initialized",
			zap.Bool("enabled", conf.GetExecutorConf().Enabled),
			zap.Bool("autoMode", conf.GetExecutorConf().AutoMode),
			zap.Bool("operationAudit", e.opAuditStore != nil))
	}

	go e.cleanCoolDowns(10*time.Minute, 10*time.Minute)
	go e.publishPendingPlans(30 * time.Second)

	return e
}

// SetOperationAuditStore 注入操作审计存储（可选，构造时已按配置自动接线）
func (e *K8sExecutor) SetOperationAuditStore(store audstore.OperationAuditStore) {
	e.opAuditStore = store
}

func (e *K8sExecutor) Execute(ctx context.Context, plan ex.ExecutionPlan) (*ex.ExecutionResult, error) {
	action := plan.Action
	// 指标标签在入口即归一为封闭枚举，外部原值不进 label
	metricAction := normalizeExecutorAction(action)
	metricKind := normalizeExecutorKind(action, plan.Kind)
	if action != ex.ActionRestartPod && action != ex.ActionScaleDeployment && action != ex.ActionScaleWorkload && action != ex.ActionDeletePod &&
		action != ex.ActionCreateHPA && action != ex.ActionUpdateHPA &&
		action != ex.ActionUpdateConfigMap && action != ex.ActionUpdateSecret &&
		action != ex.ActionUpdateResourceLimits && action != ex.ActionUpdateDeploymentImage &&
		action != ex.ActionUpdateAnnotations && action != ex.ActionUpdateLabels &&
		action != ex.ActionRolloutRestart && action != ex.ActionRolloutUndo {
		recordExecutorOutcome(metricAction, metricKind, execResultRejected)
		return nil, fmt.Errorf("unsupported action: %s", action)
	}

	autoMode := e.IsAutoMode()
	if plan.ApprovedBy == "" {
		// 未经人工审批：必须显式开启自动模式，且通过自动执行门槛（动作白名单 + 配置侧低风险 + 置信度）
		reason := "approval required"
		if autoMode {
			if allowed, denyReason := e.canAutoExecute(action, plan.Confidence); !allowed {
				reason = denyReason
			} else {
				reason = ""
			}
		}
		if reason != "" {
			audit := ex.AuditLog{
				ID:           generateAuditID(),
				Plan:         plan,
				Result:       ex.ExecutionResult{Success: false, Message: reason, Timestamp: time.Now()},
				AutoExecuted: false,
				ApprovedBy:   "",
				Timestamp:    time.Now(),
			}
			_ = e.appendAuditLog(audit)
			recordExecutorOutcome(metricAction, metricKind, execResultPending)
			return &audit.Result, nil
		}
	}

	// workload 级动作：kind 白名单校验 + 执行前 resourceVersion 一致性复核（防陈旧快照误改）
	switch action {
	case ex.ActionUpdateDeploymentImage, ex.ActionRolloutRestart, ex.ActionRolloutUndo:
		kind := planKind(plan)
		if kErr := validateWorkloadKind(kind); kErr != nil {
			recordExecutorOutcome(metricAction, metricKind, execResultRejected)
			return &ex.ExecutionResult{Success: false, Message: kErr.Error(), Timestamp: time.Now()}, kErr
		}
		if action == ex.ActionRolloutUndo && kind == "DaemonSet" {
			m := "rollout_undo 不支持 DaemonSet（无副本历史语义，请用 update_workload_image 改回旧镜像）"
			recordExecutorOutcome(metricAction, metricKind, execResultRejected)
			return &ex.ExecutionResult{Success: false, Message: m, Timestamp: time.Now()}, fmt.Errorf("%s", m)
		}
		if rvErr := e.checkExpectedResourceVersion(ctx, plan); rvErr != nil {
			recordExecutorOutcome(metricAction, metricKind, execResultRejected)
			return &ex.ExecutionResult{Success: false, Message: rvErr.Error(), Timestamp: time.Now()}, rvErr
		}
	}

	var res *ex.ExecutionResult
	var err error
	var success bool
	var msg string
	// 同步派发段计时起点：只覆盖实际 K8s 动作派发，不含早退拒绝/待审批与异步验证
	dispatchStart := time.Now()
	// 执行后验证所需的变更前快照
	var oldPod podSnapshot
	var oldTemplateJSON string
	switch action {
	case ex.ActionRestartPod:
		oldPod = e.snapshotPod(ctx, plan.Namespace, plan.ResourceName)
		err = e.restartPod(ctx, plan.Namespace, plan.ResourceName)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = "pod restarted (eviction triggers restart)"
		}
	case ex.ActionDeletePod:
		oldPod = e.snapshotPod(ctx, plan.Namespace, plan.ResourceName)
		err = e.deletePod(ctx, plan.Namespace, plan.ResourceName)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = "pod deleted"
		}
	case ex.ActionScaleDeployment:
		// F3：scale 实现硬编码 Deployments().GetScale/UpdateScale，kind 非 Deployment 会误改同名 Deployment。
		// 本期仅放行 Deployment（空值兼容历史审计）；sts 扩缩容由 scale_workload 正规实现（N3）。
		if k := planKind(plan); k != "Deployment" {
			m := fmt.Sprintf("scale_deployment 仅支持 Deployment，kind=%s 拒绝（StatefulSet 请用 scale_workload）", k)
			recordExecutorOutcome(metricAction, metricKind, execResultRejected)
			return &ex.ExecutionResult{Success: false, Message: m, Timestamp: time.Now()}, fmt.Errorf("%s", m)
		}
		// Use the requested replicas from the ExecutionPlan to scale the Deployment
		// Replicas value is optional; if 0, Kubernetes will scale to 0
		err = e.scaleDeployment(ctx, plan.Namespace, plan.ResourceName, plan.Replicas)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("scaled deployment %s/%s to %d replicas", plan.Namespace, plan.ResourceName, plan.Replicas)
		}
	case ex.ActionScaleWorkload:
		// N3：按 kind 分发扩缩容；DaemonSet 无 replicas 语义，明确拒绝。
		kind := planKind(plan)
		if kind == "DaemonSet" {
			m := "scale_workload 不支持 DaemonSet（无 replicas 字段，副本数由节点数决定）"
			recordExecutorOutcome(metricAction, metricKind, execResultRejected)
			return &ex.ExecutionResult{Success: false, Message: m, Timestamp: time.Now()}, fmt.Errorf("%s", m)
		}
		err = e.scaleWorkload(ctx, kind, plan.Namespace, plan.ResourceName, plan.Replicas)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("scaled %s %s/%s to %d replicas", kind, plan.Namespace, plan.ResourceName, plan.Replicas)
		}
	case ex.ActionCreateHPA:
		// Create HorizontalPodAutoscaler for the target Deployment
		// Use defaults if not provided
		if plan.MinReplicas == 0 {
			plan.MinReplicas = 1
		}
		if plan.MaxReplicas == 0 {
			plan.MaxReplicas = 5
		}
		if plan.TargetCPU == 0 {
			plan.TargetCPU = 50
		}
		err = e.createHPA(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("created HPA for %s/%s", plan.Namespace, plan.ResourceName)
		}
	case ex.ActionUpdateHPA:
		// Update existing HPA with new configuration
		if plan.MinReplicas == 0 {
			plan.MinReplicas = 1
		}
		if plan.MaxReplicas == 0 {
			plan.MaxReplicas = 5
		}
		if plan.TargetCPU == 0 {
			plan.TargetCPU = 50
		}
		err = e.updateHPA(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("updated HPA for %s/%s", plan.Namespace, plan.ResourceName)
		}
	case ex.ActionUpdateConfigMap:
		err = e.executeUpdateConfigMap(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("updated ConfigMap %s/%s", plan.Namespace, plan.ResourceName)
		}
	case ex.ActionUpdateSecret:
		err = e.executeUpdateSecret(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("updated Secret %s/%s", plan.Namespace, plan.ResourceName)
		}
	case ex.ActionUpdateResourceLimits:
		oldTemplateJSON = e.snapshotWorkloadTemplate(ctx, "Deployment", plan.Namespace, plan.ResourceName)
		err = e.executeUpdateResourceLimits(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("updated resource limits for %s/%s", plan.Namespace, plan.ResourceName)
		}
	case ex.ActionUpdateDeploymentImage:
		oldTemplateJSON = e.snapshotWorkloadTemplate(ctx, planKind(plan), plan.Namespace, plan.ResourceName)
		err = e.executeUpdateWorkloadImage(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("updated image for %s %s/%s to %s", planKind(plan), plan.Namespace, plan.ResourceName, plan.Image)
		}
	case ex.ActionUpdateAnnotations:
		err = e.executeUpdateAnnotations(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = "annotations updated"
		}
	case ex.ActionUpdateLabels:
		err = e.executeUpdateLabels(ctx, plan)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = "labels updated"
		}
	case ex.ActionRolloutRestart:
		err = e.rolloutRestartWorkload(ctx, planKind(plan), plan.Namespace, plan.ResourceName)
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("rollout restart triggered for %s %s/%s", planKind(plan), plan.Namespace, plan.ResourceName)
		}
	case ex.ActionRolloutUndo:
		var rev int64
		kind := planKind(plan)
		if kind == "StatefulSet" {
			rev, err = e.rolloutUndoStatefulSet(ctx, plan.Namespace, plan.ResourceName, plan.Revision)
		} else {
			rev, err = e.rolloutUndoDeployment(ctx, plan.Namespace, plan.ResourceName, plan.Revision)
		}
		if err != nil {
			msg = err.Error()
		} else {
			success = true
			msg = fmt.Sprintf("rolled back %s %s/%s to revision %d", kind, plan.Namespace, plan.ResourceName, rev)
		}
	}

	// 同步派发结束即计时：result 由业务语义（是否真正改动成功）决定，而非仅看 err
	dispatchResult := execResultFailed
	if success {
		dispatchResult = execResultSuccess
	}
	observeExecutorDispatchDuration(metricAction, time.Since(dispatchStart))
	recordExecutorOutcome(metricAction, metricKind, dispatchResult)

	audit := ex.AuditLog{
		ID:           generateAuditID(),
		Plan:         plan,
		Result:       ex.ExecutionResult{Success: success, Message: msg, Timestamp: time.Now()},
		AutoExecuted: autoMode && plan.ApprovedBy == "",
		ApprovedBy:   plan.ApprovedBy,
		Timestamp:    time.Now(),
	}
	// 模板快照只用于进程内验证回滚，不写入审计明细
	audit.Plan.OldTemplateJSON = ""
	_ = e.appendAuditLog(audit)

	if success {
		// 执行后验证：后台异步轮询目标就绪状态，结果回写审计（HTTP 请求上下文结束后仍需运行）
		verifyCtx := context.WithoutCancel(ctx)
		go e.startVerification(verifyCtx, plan, msg, oldPod, oldTemplateJSON)
	}

	e.logger.Info("Self-healing action executed",
		zap.String("action", string(plan.Action)),
		zap.Bool("success", success),
		zap.String("namespace", plan.Namespace),
		zap.String("resource", plan.ResourceName),
		zap.Bool("autoMode", autoMode))

	res = &audit.Result
	return res, err
}

func (e *K8sExecutor) IsAutoMode() bool {
	return e.autoMode.Load()
}

func (e *K8sExecutor) SetAutoMode(auto bool) {
	e.autoMode.Store(auto)
	e.logger.Info("Executor auto mode changed", zap.Bool("auto", auto))
}

func (e *K8sExecutor) GetAuditLogs(ctx context.Context, filters map[string]string) ([]ex.AuditLog, error) {
	return e.auditStore.List(filters)
}

// CountAuditLogs 按过滤条件计数（不加载行）
func (e *K8sExecutor) CountAuditLogs(ctx context.Context, filters map[string]string) (int64, error) {
	return e.auditStore.Count(filters)
}

// HasPendingPlan 当前告警周期是否已有待审批计划
func (e *K8sExecutor) HasPendingPlan(fingerprint string, startsAt time.Time) (bool, error) {
	return e.auditStore.HasPendingPlan(fingerprint, startsAt)
}

// CancelPendingPlans 作废该周期的待审批计划
func (e *K8sExecutor) CancelPendingPlans(fingerprint string, startsAt time.Time) error {
	return e.auditStore.CancelPendingPlans(fingerprint, startsAt)
}

// GetAuditLogByID 按审计记录 ID 查询单条记录
func (e *K8sExecutor) GetAuditLogByID(id string) (*ex.AuditLog, error) {
	return e.auditStore.GetByID(id)
}

// MarkAuditApproved 审批执行后回写原审计记录的审批态与结果，
// 使重复审批命中 ApprovedBy 冲突检查而非再次执行
func (e *K8sExecutor) MarkAuditApproved(id string, approver string, success bool, message string) error {
	return e.auditStore.MarkApproved(id, approver, success, message)
}

// ReserveAuditApproval 执行前原子占位审批态（跨副本防双执行）
func (e *K8sExecutor) ReserveAuditApproval(id string, approver string) error {
	return e.auditStore.ReserveApproval(id, approver)
}

func (e *K8sExecutor) appendAuditLog(a ex.AuditLog) error {
	var errs []error
	if err := e.auditStore.Save(a); err != nil {
		errs = append(errs, err)
	}
	// Also persist an OperationAuditLog if the store is configured
	if e.opAuditStore != nil {
		operator := a.Plan.ApprovedBy
		if operator == "" {
			operator = "system"
		}
		op := maudit.OperationAuditLog{
			Operator:     operator,
			Action:       string(a.Plan.Action),
			ResourceType: a.Plan.Target,
			ResourceName: a.Plan.ResourceName,
			Namespace:    a.Plan.Namespace,
			Result:       a.Result.Message,
			Reason:       a.Plan.Reason,
			Timestamp:    a.Timestamp,
			Details:      "",
		}
		if err := e.opAuditStore.Save(op); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 && e.logger != nil {
		e.logger.Error("failed to persist execution audit log", zap.Errors("errors", errs))
	}
	return errors.Join(errs...)
}

func (e *K8sExecutor) RecordAudit(_ context.Context, log ex.AuditLog) error {
	return e.appendAuditLog(log)
}

func (e *K8sExecutor) restartPod(ctx context.Context, namespace, name string) error {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}

	pod, err := e.k8sClient.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("获取 Pod 信息失败: %w", err)
	}

	// 裸 Pod（无控制器）驱逐后不会重建，重启等于永久减副本，拒绝执行
	if len(pod.OwnerReferences) == 0 {
		return fmt.Errorf("refusing to restart bare Pod %s/%s without controller: it will not be recreated", namespace, name)
	}

	if pod.Status.Phase != corev1.PodRunning && pod.Status.Phase != corev1.PodSucceeded {
		return fmt.Errorf("pod 状态为 %s，拒绝重启", pod.Status.Phase)
	}

	for _, cs := range pod.Status.ContainerStatuses {
		maxRestart := e.cfg.GetExecutorConf().MaxRestartCount
		if int(cs.RestartCount) > maxRestart {
			return fmt.Errorf("容器 %s 重启次数 %d > %d，需人工介入", cs.Name, cs.RestartCount, maxRestart)
		}
	}

	coolKey := fmt.Sprintf("restart:%s:%s", namespace, name)
	coolDuration := time.Duration(e.cfg.GetExecutorConf().CoolDownMinutes) * time.Minute
	if last, ok := e.coolDowns.Load(coolKey); ok {
		if since := time.Since(last.(time.Time)); since < coolDuration {
			return fmt.Errorf("在冷却期内（剩余 %v）", coolDuration-since)
		}
	}

	// Use eviction API for safe pod restart (respects PDB, graceful termination)
	// If eviction fails, fall back to delete with grace period
	eviction := &policyv1.Eviction{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
	}
	err = e.k8sClient.CoreV1().Pods(namespace).EvictV1(ctx, eviction)
	if err != nil {
		e.logger.Warn("Eviction failed, falling back to delete", zap.Error(err), zap.String("namespace", namespace), zap.String("pod", name))
		gracePeriod := int64(e.cfg.GetExecutorConf().GracePeriodSec)
		err = e.k8sClient.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{
			GracePeriodSeconds: &gracePeriod,
		})
	}
	if err == nil {
		e.coolDowns.Store(coolKey, time.Now())
	}
	return err
}

func (e *K8sExecutor) deletePod(ctx context.Context, namespace, name string) error {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	// 裸 Pod（无控制器）删除后不会重建，拒绝执行
	pod, err := e.k8sClient.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Pod: %w", err)
	}
	if len(pod.OwnerReferences) == 0 {
		return fmt.Errorf("refusing to delete bare Pod %s/%s without controller: it will not be recreated", namespace, name)
	}
	gracePeriod := int64(e.cfg.GetExecutorConf().DeleteGracePeriodSec)
	return e.k8sClient.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{
		GracePeriodSeconds: &gracePeriod,
	})
}

func (e *K8sExecutor) scaleDeployment(ctx context.Context, namespace, name string, replicas int32) error {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	maxReplicas := e.cfg.GetExecutorConf().MaxReplicas
	if replicas > int32(maxReplicas) { //nolint:gosec
		return fmt.Errorf("目标副本数 %d 超过上限 (%d)，拒绝扩缩", replicas, maxReplicas)
	}
	// Get current scale for the Deployment
	scale, err := e.k8sClient.AppsV1().Deployments(namespace).GetScale(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	// Update replicas
	scale.Spec.Replicas = replicas
	// Apply the new scale
	_, err = e.k8sClient.AppsV1().Deployments(namespace).UpdateScale(ctx, name, scale, metav1.UpdateOptions{})
	return err
}

// rolloutRestartDeployment triggers a rolling restart by patching the pod template
// annotation, equivalent to `kubectl rollout restart deployment/<name>`
func (e *K8sExecutor) rolloutRestartDeployment(ctx context.Context, namespace, name string) error {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Deployment: %w", err)
	}
	if deploy.Spec.Template.Annotations == nil {
		deploy.Spec.Template.Annotations = make(map[string]string)
	}
	deploy.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().Format(time.RFC3339)
	_, err = e.k8sClient.AppsV1().Deployments(namespace).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

// rolloutUndoDeployment 回滚 Deployment 到历史 ReplicaSet 版本，等价 kubectl rollout undo。
// targetRevision 为 0 时回滚到上一版本。返回实际回滚到的 revision。
func (e *K8sExecutor) rolloutUndoDeployment(ctx context.Context, namespace, name string, targetRevision int64) (int64, error) {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return 0, fmt.Errorf("get Deployment: %w", err)
	}
	rsList, err := e.k8sClient.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, fmt.Errorf("list ReplicaSets: %w", err)
	}
	type revisionedRS struct {
		rs       *appsv1.ReplicaSet
		revision int64
	}
	var histories []revisionedRS
	var currentRev int64
	for i := range rsList.Items {
		rs := &rsList.Items[i]
		if !metav1.IsControlledBy(rs, deploy) {
			continue
		}
		rev, convErr := strconv.ParseInt(rs.Annotations["deployment.kubernetes.io/revision"], 10, 64)
		if convErr != nil {
			continue
		}
		if rs.Spec.Replicas != nil && *rs.Spec.Replicas > 0 {
			currentRev = rev
		}
		histories = append(histories, revisionedRS{rs: rs, revision: rev})
	}
	if len(histories) == 0 {
		return 0, fmt.Errorf("deployment %s/%s 没有可用的历史版本（ReplicaSet revision）", namespace, name)
	}
	var target *revisionedRS
	if targetRevision > 0 {
		for i := range histories {
			if histories[i].revision == targetRevision {
				target = &histories[i]
				break
			}
		}
		if target == nil {
			return 0, fmt.Errorf("未找到 revision %d 的历史版本", targetRevision)
		}
	} else {
		// 默认回滚到上一版本：小于当前 revision 的最大者
		for i := range histories {
			if histories[i].revision >= currentRev {
				continue
			}
			if target == nil || histories[i].revision > target.revision {
				target = &histories[i]
			}
		}
		if target == nil {
			return 0, fmt.Errorf("deployment %s/%s 没有更早的历史版本可回滚（当前 revision %d）", namespace, name, currentRev)
		}
	}
	tmpl := target.rs.Spec.Template.DeepCopy()
	delete(tmpl.Labels, "pod-template-hash")
	deploy.Spec.Template = *tmpl
	if _, err = e.k8sClient.AppsV1().Deployments(namespace).Update(ctx, deploy, metav1.UpdateOptions{}); err != nil {
		return 0, fmt.Errorf("update Deployment: %w", err)
	}
	return target.revision, nil
}

// podSnapshot 执行前的 Pod 快照，供执行后验证使用
type podSnapshot struct {
	uid        types.UID
	selector   string // 控制器的标签选择器（Pod 删除后仍可据此找替代 Pod）
	ownerName  string // 控制器描述，如 "Deployment nginx"
	controller bool   // 是否有控制器管理（裸 Pod 删除后不会重建）
	// siblingUIDs 执行前控制器下所有 Pod 的 UID 集合。验证时据此识别"真替身"
	// （当前 Pod − 执行前集合），避免把动作前就健康的兄弟 Pod 误当成新 Pod。
	siblingUIDs map[types.UID]bool
	actionTime  time.Time // 执行时刻（辅助判断）
}

// snapshotPod 抓取 Pod 及其控制器信息（执行前调用；失败返回零值，验证退化为按名字判断）
func (e *K8sExecutor) snapshotPod(ctx context.Context, namespace, name string) podSnapshot {
	if namespace == "" {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	pod, err := e.k8sClient.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return podSnapshot{}
	}
	snap := podSnapshot{uid: pod.UID, actionTime: time.Now()}
	selector, ownerName, err := e.podOwnerSelector(ctx, namespace, pod)
	if err == nil {
		snap.selector = selector
		snap.ownerName = ownerName
		snap.controller = true
		// 快照执行前控制器下所有兄弟 Pod 的 UID，供验证识别真替身（与名字排序无关）
		if pods, listErr := e.k8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector}); listErr == nil {
			snap.siblingUIDs = make(map[types.UID]bool, len(pods.Items))
			for i := range pods.Items {
				snap.siblingUIDs[pods.Items[i].UID] = true
			}
		}
	}
	return snap
}

// createHPA creates a Horizontal Pod Autoscaler for the given Deployment
func (e *K8sExecutor) createHPA(ctx context.Context, plan ex.ExecutionPlan) error {
	if e.k8sClient == nil {
		return fmt.Errorf("k8s client is nil")
	}
	hpaName := plan.ResourceName + "-hpa"
	hpa := &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{
			Name:      hpaName,
			Namespace: plan.Namespace,
		},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				Kind:       "Deployment",
				Name:       plan.ResourceName,
				APIVersion: "apps/v1",
			},
			MinReplicas: &plan.MinReplicas,
			MaxReplicas: plan.MaxReplicas,
			Metrics: []autoscalingv2.MetricSpec{
				{
					Type: autoscalingv2.ResourceMetricSourceType,
					Resource: &autoscalingv2.ResourceMetricSource{
						Name: corev1.ResourceCPU,
						Target: autoscalingv2.MetricTarget{
							Type:               autoscalingv2.MetricTargetType("Utilization"),
							AverageUtilization: &plan.TargetCPU,
						},
					},
				},
			},
		},
	}
	_, err := e.k8sClient.AutoscalingV2().HorizontalPodAutoscalers(plan.Namespace).Create(ctx, hpa, metav1.CreateOptions{})
	return err
}

// updateHPA updates an existing Horizontal Pod Autoscaler for the given Deployment
func (e *K8sExecutor) updateHPA(ctx context.Context, plan ex.ExecutionPlan) error {
	if e.k8sClient == nil {
		return fmt.Errorf("k8s client is nil")
	}
	hpaName := plan.ResourceName + "-hpa"
	existing, err := e.k8sClient.AutoscalingV2().HorizontalPodAutoscalers(plan.Namespace).Get(ctx, hpaName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	existing.Spec.MinReplicas = &plan.MinReplicas
	existing.Spec.MaxReplicas = plan.MaxReplicas
	existing.Spec.Metrics = []autoscalingv2.MetricSpec{
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceCPU,
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.MetricTargetType("Utilization"),
					AverageUtilization: &plan.TargetCPU,
				},
			},
		},
	}
	_, err = e.k8sClient.AutoscalingV2().HorizontalPodAutoscalers(plan.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

// autoExecutableActions 允许自动执行的动作白名单：仅 Pod 级安全重启
// （eviction 尊重 PDB，且受重启次数上限与冷却期护栏约束）。
// 滚动重启/扩缩容/删除/改镜像/改配置等一律转人工提案，避免 LLM 自报置信度驱动高危操作。
var autoExecutableActions = map[ex.ActionType]bool{
	ex.ActionRestartPod: true,
}

// canAutoExecute 自动执行门槛：动作白名单 + 配置（规则侧）显式声明的低风险与正阈值 + 置信度达标。
// LLM 自报的 plan.Risk / plan.Confidence 不能作为唯一依据。
func (e *K8sExecutor) canAutoExecute(action ex.ActionType, confidence float64) (bool, string) {
	if !autoExecutableActions[action] {
		return false, "pending approval: action is not allowed for auto-execution"
	}
	if e.cfg == nil {
		return false, "pending approval: executor configuration missing"
	}
	ac, ok := e.cfg.GetExecutorConf().Actions[string(action)]
	if !ok || !strings.EqualFold(strings.TrimSpace(ac.Risk), "low") || ac.AutoThreshold <= 0 {
		return false, "pending approval: action is not configured as low-risk auto-executable"
	}
	if confidence < ac.AutoThreshold {
		return false, "pending approval: confidence below threshold"
	}
	return true, ""
}

func (e *K8sExecutor) getActionConf(action string) cfg.ActionConf {
	if e.cfg == nil {
		return cfg.ActionConf{Risk: "low", AutoThreshold: 0.0}
	}
	acMap := e.cfg.GetExecutorConf().Actions
	if ac, ok := acMap[action]; ok {
		if ac.Risk == "" {
			ac.Risk = "low"
		}
		if ac.AutoThreshold < 0 {
			ac.AutoThreshold = 0
		}
		return ac
	}
	return cfg.ActionConf{Risk: "low", AutoThreshold: 0.0}
}

func generateAuditID() string {
	return fmt.Sprintf("audit-%s", uuid.New().String())
}

func matchesAuditLog(a ex.AuditLog, filters map[string]string) bool {
	if len(filters) == 0 {
		return true
	}
	if v, ok := filters["action"]; ok {
		if !strings.EqualFold(string(a.Plan.Action), v) {
			return false
		}
	}
	if v, ok := filters["namespace"]; ok {
		if a.Plan.Namespace != v {
			return false
		}
	}
	if v, ok := filters["autoExecuted"]; ok {
		if (v == "true" && !a.AutoExecuted) || (v == "false" && a.AutoExecuted) {
			return false
		}
	}
	if v, ok := filters["fingerprint"]; ok {
		if a.Plan.Fingerprint != v {
			return false
		}
	}
	return true
}

func (e *K8sExecutor) cleanCoolDowns(interval, maxAge time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			e.logger.Info("cleanCoolDowns stopped")
			return
		case <-ticker.C:
			now := time.Now()
			e.coolDowns.Range(func(key, value interface{}) bool {
				if now.Sub(value.(time.Time)) > maxAge {
					e.coolDowns.Delete(key)
				}
				return true
			})
		}
	}
}

func (e *K8sExecutor) Stop() {
	e.logger.Info("K8s executor stopped")
	close(e.stopCh)
}

func (e *K8sExecutor) executeUpdateConfigMap(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	cm, err := e.k8sClient.CoreV1().ConfigMaps(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get ConfigMap: %w", err)
	}
	if cm.Data == nil {
		cm.Data = make(map[string]string)
	}
	for k, v := range plan.ConfigData {
		cm.Data[k] = v
	}
	_, err = e.k8sClient.CoreV1().ConfigMaps(ns).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (e *K8sExecutor) executeUpdateSecret(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	s, err := e.k8sClient.CoreV1().Secrets(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Secret: %w", err)
	}
	if s.StringData == nil {
		s.StringData = make(map[string]string)
	}
	for k, v := range plan.ConfigData {
		s.StringData[k] = v
	}
	_, err = e.k8sClient.CoreV1().Secrets(ns).Update(ctx, s, metav1.UpdateOptions{})
	return err
}

func (e *K8sExecutor) executeUpdateResourceLimits(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Deployment: %w", err)
	}
	idx, err := findContainerIndex(deploy, plan.ContainerName)
	if err != nil {
		return err
	}
	if len(plan.ConfigData) > 0 {
		if err := e.parseResourceLimitsFromConfig(plan.ConfigData, &deploy.Spec.Template.Spec.Containers[idx]); err != nil {
			return err
		}
	}
	_, err = e.k8sClient.AppsV1().Deployments(ns).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

// findContainerIndex 定位目标容器；指定了容器名但不存在时报错，
// 不得静默落到第一个容器（避免改错对象）
func findContainerIndex(deploy *appsv1.Deployment, containerName string) (int, error) {
	if containerName == "" {
		return 0, nil
	}
	for i, c := range deploy.Spec.Template.Spec.Containers {
		if c.Name == containerName {
			return i, nil
		}
	}
	return 0, fmt.Errorf("container %q not found in Deployment %s", containerName, deploy.Name)
}

func (e *K8sExecutor) parseResourceLimitsFromConfig(data map[string]string, c *corev1.Container) error {
	apply := func(key string, list *corev1.ResourceList, name corev1.ResourceName) error {
		v, ok := data[key]
		if !ok {
			return nil
		}
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return fmt.Errorf("invalid %s %q: %w", key, v, err)
		}
		if *list == nil {
			*list = corev1.ResourceList{}
		}
		(*list)[name] = q
		return nil
	}
	if err := apply("cpu_limit", &c.Resources.Limits, corev1.ResourceCPU); err != nil {
		return err
	}
	if err := apply("memory_limit", &c.Resources.Limits, corev1.ResourceMemory); err != nil {
		return err
	}
	if err := apply("cpu_request", &c.Resources.Requests, corev1.ResourceCPU); err != nil {
		return err
	}
	return apply("memory_request", &c.Resources.Requests, corev1.ResourceMemory)
}

func (e *K8sExecutor) executeUpdateDeploymentImage(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Deployment: %w", err)
	}
	idx, err := findContainerIndex(deploy, plan.ContainerName)
	if err != nil {
		return err
	}
	deploy.Spec.Template.Spec.Containers[idx].Image = plan.Image
	_, err = e.k8sClient.AppsV1().Deployments(ns).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

func (e *K8sExecutor) executeUpdateAnnotations(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Deployment: %w", err)
	}
	if deploy.Annotations == nil {
		deploy.Annotations = make(map[string]string)
	}
	for k, v := range plan.Annotations {
		deploy.Annotations[k] = v
	}
	_, err = e.k8sClient.AppsV1().Deployments(ns).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

func (e *K8sExecutor) executeUpdateLabels(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	deploy, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Deployment: %w", err)
	}
	if deploy.Labels == nil {
		deploy.Labels = make(map[string]string)
	}
	for k, v := range plan.Labels {
		deploy.Labels[k] = v
	}
	_, err = e.k8sClient.AppsV1().Deployments(ns).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

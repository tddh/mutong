package executor

import (
	"context"
	"strings"
	"time"

	"gitee.com/tddh/mutong/interfaces"
	diagModel "gitee.com/tddh/mutong/models/diagnosis"
	exModel "gitee.com/tddh/mutong/models/executor"
	uuid "github.com/google/uuid"
)

// RemediationBridge connects Diagnosis results to Execution plans and execution
// logic. It implements the Phase 1 design:
// DiagnosisResult -> RemediationSuggestion -> ShouldExecute? -> ExecutionPlan -> Executor
type RemediationBridge struct{}

// NewRemediationBridge creates a new bridge instance
func NewRemediationBridge() *RemediationBridge {
	return &RemediationBridge{}
}

// autoExecutableRemediationActions 允许自动执行的动作白名单（含 LLM 旧命名别名）。
// 仅 Pod 级安全重启；滚动重启、扩缩容、删除、改镜像/配置/资源等一律转人工提案。
var autoExecutableRemediationActions = map[string]bool{
	string(exModel.ActionRestartPod): true,
	"Restart":                        true,
}

// ShouldExecute decides whether to auto-execute a remediation based on
// remediation risk and autoMode. This implementation follows a conservative rule:
//   - AutoFixable must be true
//   - 动作必须在自动执行白名单内（危险动作与滚动重启永远不可自动执行）
//   - 仅 RiskLevel == "low" 且 autoMode 显式开启时允许自动执行
//   - medium/high/未知风险一律人工审批；执行器侧还会按配置再次校验风险与阈值，
//     LLM 自报的风险/置信度不能作为唯一依据
func (b *RemediationBridge) ShouldExecute(remediation diagModel.RemediationSuggestion, autoMode bool) bool {
	if !remediation.AutoFixable || !autoMode {
		return false
	}
	if !autoExecutableRemediationActions[remediation.Action] {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(remediation.RiskLevel), "low")
}

// CreatePlanFromDiagnosis converts the diagnosis result into an ExecutionPlan.
// It returns the plan and a boolean indicating whether the plan should be auto-executed
// based on the autoMode flag and remediation risk.
func (b *RemediationBridge) CreatePlanFromDiagnosis(result *diagModel.DiagnosisResult, autoMode bool) (*exModel.ExecutionPlan, bool) {
	if result == nil {
		return nil, false
	}
	if len(result.RootCauses) == 0 || len(result.Remediations) == 0 {
		return nil, false
	}

	root := result.RootCauses[0]
	rem := result.Remediations[0]

	// Map remediation action to executor ActionType with conservative defaults
	var action exModel.ActionType
	switch rem.Action {
	// 标准枚举直通（知识库与执行工具统一使用该命名）
	case string(exModel.ActionRestartPod):
		action = exModel.ActionRestartPod
	case string(exModel.ActionScaleDeployment):
		action = exModel.ActionScaleDeployment
	case string(exModel.ActionDeletePod):
		action = exModel.ActionDeletePod
	case string(exModel.ActionCreateHPA):
		action = exModel.ActionCreateHPA
	case string(exModel.ActionUpdateHPA):
		action = exModel.ActionUpdateHPA
	case string(exModel.ActionUpdateConfigMap):
		action = exModel.ActionUpdateConfigMap
	case string(exModel.ActionUpdateSecret):
		action = exModel.ActionUpdateSecret
	case string(exModel.ActionUpdateResourceLimits):
		action = exModel.ActionUpdateResourceLimits
	case string(exModel.ActionUpdateDeploymentImage):
		action = exModel.ActionUpdateDeploymentImage
	case string(exModel.ActionUpdateAnnotations):
		action = exModel.ActionUpdateAnnotations
	case string(exModel.ActionUpdateLabels):
		action = exModel.ActionUpdateLabels
	case string(exModel.ActionRolloutRestart):
		action = exModel.ActionRolloutRestart
	case string(exModel.ActionRolloutUndo):
		action = exModel.ActionRolloutUndo
	// 新工具名（提示词决策树让 LLM 输出这些 action）：映射到对应 ActionType，
	// 由下方参数化门禁拒绝（改镜像缺 image/目标），不回落 restart_pod 复活原 bug。
	case "update_workload_image":
		action = exModel.ActionUpdateDeploymentImage
	case "rollout_restart_workload":
		action = exModel.ActionRolloutRestart
	case "scale_workload":
		action = exModel.ActionScaleWorkload
	case "rollout_undo_workload":
		action = exModel.ActionRolloutUndo
	// 兼容 LLM 诊断输出的旧命名
	case "Restart":
		action = exModel.ActionRestartPod
	case "Scale":
		action = exModel.ActionScaleDeployment
	case "Delete":
		action = exModel.ActionDeletePod
	case "CreateHPA":
		action = exModel.ActionCreateHPA
	case "UpdateHPA":
		action = exModel.ActionUpdateHPA
	case "UpdateConfig":
		action = exModel.ActionUpdateConfigMap
	case "UpdateSecret":
		action = exModel.ActionUpdateSecret
	case "AdjustLimits":
		action = exModel.ActionUpdateResourceLimits
	case "adjust_resource_limits":
		// MCP 工具名（deep_diagnosis 提示词让 LLM 输出此名）；缺资源值参数时
		// 由下方参数化门禁拒绝，与 update_resource_limits 行为一致。
		action = exModel.ActionUpdateResourceLimits
	case "Rollback":
		action = exModel.ActionRolloutUndo
	case "UpdateAnnotation":
		action = exModel.ActionUpdateAnnotations
	case "UpdateLabel":
		action = exModel.ActionUpdateLabels
	default:
		// 未识别的 action（知识库中文指引、LLM 自由文本等）属 advisory，不猜测回落。
		// 旧逻辑按资源类型猜 restart_pod/scale_deployment，产生审批后必被守卫拒绝的
		// 垃圾计划。诊断建议文本仍展示；执行提议由 MCP 工具显式带参发起。
		return nil, false
	}

	// bridge 只能生成"可被完整参数化"的计划。诊断结果（规则或 LLM remediation）不携带
	// 目标镜像、资源值、明确副本数，也无法保证根因资源类型与动作层级匹配。这类动作若照样
	// 产出计划，批准后必然执行失败：改镜像/调资源缺参数、对 Pod 名执行 Deployment 级动作、
	// 扩缩容缺副本数会误缩到 0。因此这里直接不生成，改由 MCP 执行工具（AI 显式带上
	// image/configData/replicas、且已定位到正确目标）发起提议。
	switch action {
	case exModel.ActionUpdateDeploymentImage, exModel.ActionUpdateResourceLimits:
		// 诊断不产出目标镜像 / 具体资源值
		return nil, false
	case exModel.ActionScaleDeployment, exModel.ActionScaleWorkload:
		// 诊断不产出明确副本数，避免缩容到 0
		return nil, false
	case exModel.ActionRolloutRestart:
		// 工作负载级动作：根因资源必须是可在线改模板的三类 workload，否则 target 会是 Pod 名而失败
		switch root.ResourceType {
		case "Deployment", "StatefulSet", "DaemonSet":
		default:
			return nil, false
		}
	case exModel.ActionRolloutUndo:
		// 回滚当前仅支持 Deployment（STS/DS 涉存储模板风险，二期）
		if root.ResourceType != "Deployment" {
			return nil, false
		}
	}

	// Build a reasonable Target identifier
	target := ""
	if root.Namespace != "" {
		target = root.Namespace + "/" + root.ResourceName
	} else {
		target = root.ResourceName
	}

	plan := &exModel.ExecutionPlan{
		ID:           uuid.New().String(),
		Action:       action,
		Target:       target,
		Namespace:    root.Namespace,
		ResourceName: root.ResourceName,
		Reason:       result.Summary,
		Confidence:   root.Confidence,
		Risk:         exModel.RiskLevel(rem.RiskLevel),
		ApprovedBy:   "",
		Fingerprint:  result.Request.Fingerprint,
		CreatedAt:    time.Now(),
	}

	// Kind 仅 workload 级动作携带；Pod/Node 级动作留空（执行器按动作而非 Kind 分派）
	switch action {
	case exModel.ActionRolloutRestart, exModel.ActionRolloutUndo, exModel.ActionUpdateDeploymentImage,
		exModel.ActionUpdateResourceLimits, exModel.ActionScaleDeployment, exModel.ActionScaleWorkload:
		plan.Kind = root.ResourceType
	}

	shouldAuto := b.ShouldExecute(rem, autoMode)
	return plan, shouldAuto
}

// ExecuteRemediation delegates the execution of the given plan to the provided executor.
func (b *RemediationBridge) ExecuteRemediation(ctx context.Context, plan *exModel.ExecutionPlan, executor interfaces.Executor) (*exModel.ExecutionResult, error) {
	if plan == nil {
		return nil, nil
	}
	// Execute expects a value, so dereference the pointer
	res, err := executor.Execute(ctx, *plan)
	return res, err
}

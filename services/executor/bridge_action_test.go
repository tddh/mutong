package executor

import (
	"testing"

	diagModel "gitee.com/tddh/mutong/models/diagnosis"
	ex "gitee.com/tddh/mutong/models/executor"
)

// 提示词决策树让 LLM 输出 action="update_workload_image"。bridge 必须识别它并
// 走参数化门禁（缺 image/目标）拒绝生成计划，绝不能回落 restart_pod——否则
// 审批后对 Pending Pod 执行重启被守卫拒绝，复活本次要修的原 bug。
func TestBridge_ImagePullActionNoRestartFallback(t *testing.T) {
	b := NewRemediationBridge()
	for _, action := range []string{"update_workload_image", "rollout_restart_workload"} {
		result := &diagModel.DiagnosisResult{
			Summary:    "镜像拉取失败",
			RootCauses: []diagModel.RootCause{{ResourceType: "Pod", ResourceName: "nginx-abc", Namespace: "default", Confidence: 0.9}},
			Remediations: []diagModel.RemediationSuggestion{
				{Action: action, RiskLevel: "high", AutoFixable: false},
			},
		}
		plan, _ := b.CreatePlanFromDiagnosis(result, true)
		if plan != nil {
			t.Errorf("action=%s 对 Pod 根因不应生成计划（应由 MCP 工具带参提议），got action=%s", action, plan.Action)
		}
	}
}

// update_workload_image 映射到 UpdateDeploymentImage 后被参数化门禁拒绝（不产 restart 计划）
func TestBridge_UpdateWorkloadImageMapsToImageAction(t *testing.T) {
	b := NewRemediationBridge()
	// Deployment 根因 + update_workload_image：仍因缺 image 被门禁拒绝
	result := &diagModel.DiagnosisResult{
		Summary:    "镜像拉取失败",
		RootCauses: []diagModel.RootCause{{ResourceType: "Deployment", ResourceName: "nginx", Namespace: "default", Confidence: 0.9}},
		Remediations: []diagModel.RemediationSuggestion{
			{Action: "update_workload_image", RiskLevel: "high", AutoFixable: false},
		},
	}
	plan, _ := b.CreatePlanFromDiagnosis(result, true)
	if plan != nil {
		t.Errorf("update_workload_image 缺 image 参数不应生成计划，got action=%s", plan.Action)
	}
}

// rollout_restart_workload 对三类 workload 根因可生成计划（kind 正确），对 Pod 根因拒绝
func TestBridge_RolloutRestartWorkloadKindGate(t *testing.T) {
	b := NewRemediationBridge()
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
		result := &diagModel.DiagnosisResult{
			Summary:    "需滚动重启",
			RootCauses: []diagModel.RootCause{{ResourceType: kind, ResourceName: "app", Namespace: "default", Confidence: 0.9}},
			Remediations: []diagModel.RemediationSuggestion{
				{Action: "rollout_restart_workload", RiskLevel: "medium", AutoFixable: false},
			},
		}
		plan, _ := b.CreatePlanFromDiagnosis(result, false)
		if plan == nil {
			t.Errorf("kind=%s 应生成 rollout_restart 计划", kind)
			continue
		}
		if plan.Action != ex.ActionRolloutRestart || plan.Kind != kind {
			t.Errorf("kind=%s 计划 action=%s kind=%s 不符", kind, plan.Action, plan.Kind)
		}
	}
}
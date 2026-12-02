package executor

import (
	"strings"
	"testing"

	diagModel "gitee.com/tddh/mutong/models/diagnosis"
	ex "gitee.com/tddh/mutong/models/executor"
)

// 1a：未识别 action（知识库中文指引）不猜测回落，不产计划
func TestBridge_UnknownActionNoPlan(t *testing.T) {
	b := NewRemediationBridge()
	for _, action := range []string{"排查崩溃 Pod", "排查内存问题", "排查 CPU 限流", "人工排查", "解决 Pod 调度问题"} {
		result := &diagModel.DiagnosisResult{
			Summary:    "test",
			RootCauses: []diagModel.RootCause{{ResourceType: "Pod", ResourceName: "p", Namespace: "default", Confidence: 0.9}},
			Remediations: []diagModel.RemediationSuggestion{
				{Action: action, RiskLevel: "low", AutoFixable: false},
			},
		}
		if plan, _ := b.CreatePlanFromDiagnosis(result, true); plan != nil {
			t.Errorf("advisory action %q 不应产计划，got %s", action, plan.Action)
		}
	}
	// Deployment 根因 + 未识别 action 同样不猜测
	result := &diagModel.DiagnosisResult{
		RootCauses:   []diagModel.RootCause{{ResourceType: "Deployment", ResourceName: "d", Namespace: "default", Confidence: 0.9}},
		Remediations: []diagModel.RemediationSuggestion{{Action: "检查 Deployment 发布状态"}},
	}
	if plan, _ := b.CreatePlanFromDiagnosis(result, true); plan != nil {
		t.Errorf("Deployment advisory 不应产计划，got %s", plan.Action)
	}
}

// 1a 回归：显式枚举仍产计划（restart_pod 是白名单内合法动作，假死场景用）
func TestBridge_ExplicitEnumStillPlans(t *testing.T) {
	b := NewRemediationBridge()
	result := &diagModel.DiagnosisResult{
		RootCauses:   []diagModel.RootCause{{ResourceType: "Pod", ResourceName: "p", Namespace: "default", Confidence: 0.9}},
		Remediations: []diagModel.RemediationSuggestion{{Action: "restart_pod", RiskLevel: "low", AutoFixable: true}},
	}
	plan, shouldAuto := b.CreatePlanFromDiagnosis(result, true)
	if plan == nil || plan.Action != ex.ActionRestartPod {
		t.Fatal("显式 restart_pod 枚举应产计划")
	}
	if !shouldAuto {
		t.Fatal("low risk + autoMode + AutoFixable 应允许自动执行（机制保留）")
	}
}

// 1e：回查判定纯函数——firing → 待确认+success=true；resolved → 验证通过
func TestRecurrenceOutcome(t *testing.T) {
	msg, success := recurrenceOutcome("updated image", "rollout 完成", true)
	if !success || !strings.Contains(msg, "就绪·待告警恢复确认") {
		t.Errorf("firing 回查应为待确认+success=true，got %q/%v", msg, success)
	}
	if strings.Contains(msg, "就绪但告警未恢复") {
		t.Error("旧降级串不应再产生")
	}
	msg2, success2 := recurrenceOutcome("updated image", "rollout 完成", false)
	if !success2 || !strings.Contains(msg2, "执行验证通过") {
		t.Errorf("resolved 回查应为验证通过，got %q/%v", msg2, success2)
	}
}
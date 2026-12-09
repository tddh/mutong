package executor

import (
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

// N8：StatefulSet/DaemonSet/Service firing 告警必须触发自动诊断。
func TestShouldAutoDiagnoseExpandedKinds(t *testing.T) {
	p := &AutoDiagnosisPipeline{}
	for _, kind := range []string{"Pod", "Node", "Deployment", "StatefulSet", "DaemonSet", "Service"} {
		alert := &alert_models.ProcessedAlert{
			EnrichedAlert: alert_models.EnrichedAlert{
				Alert:        alert_models.Alert{Status: "firing"},
				ResourceType: kind,
			},
			Routing: alert_models.RoutingResult{Severity: "warning"},
		}
		if !p.ShouldAutoDiagnose(alert) {
			t.Errorf("kind=%s firing warning 应触发自动诊断", kind)
		}
	}
	// 未建模 Kind 仍拒绝
	alert := &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Status: "firing"},
			ResourceType: "CustomResource",
		},
		Routing: alert_models.RoutingResult{Severity: "warning"},
	}
	if p.ShouldAutoDiagnose(alert) {
		t.Error("未建模 Kind 不应触发")
	}
}

// N8：resolved 收尾钩子被调用（草稿生成由钩子内部判定记录存在性）。
func TestResolvedTriggersRetroHook(t *testing.T) {
	p := &AutoDiagnosisPipeline{resolvedFP: map[string]time.Time{}}
	called := make(chan string, 1)
	p.SetResolvedRetroHook(func(fp string) { called <- fp })

	alert := &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert: alert_models.Alert{Fingerprint: "fp-x", Status: "resolved"},
		},
	}
	p.markResolved(alert)

	select {
	case fp := <-called:
		if fp != "fp-x" {
			t.Fatalf("hook fingerprint = %q", fp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resolved 应触发收尾钩子")
	}
}

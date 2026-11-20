package diagnosis

import (
	"context"
	"testing"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_models "gitee.com/tddh/mutong/models/diagnosis"
)

// Agent 异常（含 panic）后并发槽位必须释放，不得永久降级
func TestAgentSlotReleasedOnFailure(t *testing.T) {
	alerts := map[string]*alert_models.ProcessedAlert{
		"fp-panic": makeAlert("fp-panic", "Pod", "p1", "prod", "SomeUnknownAlert"),
	}
	engine := newTestEngine(alerts)
	// nil chatModel：Run 必然失败或 panic，验证槽位不泄漏
	engine.WithEinoAgent(NewDiagnosisAgent(nil, nil, &mockDiagLogger{}))

	func() {
		defer func() { _ = recover() }()
		_, _ = engine.Diagnose(context.Background(), diagnosis_models.DiagnosisRequest{Fingerprint: "fp-panic"})
	}()

	if !engine.acquireAgentSlot() || !engine.acquireAgentSlot() {
		t.Fatal("both agent slots must be available after failed run")
	}
	engine.releaseAgentSlot()
	engine.releaseAgentSlot()
}

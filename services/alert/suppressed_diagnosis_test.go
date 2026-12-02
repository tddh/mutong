package alert

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"gitee.com/tddh/mutong/interfaces"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

type countingPipeline struct {
	calls atomic.Int64
}

func (p *countingPipeline) OnAlertProcessed(ctx context.Context, alert *alert_models.ProcessedAlert) {
	p.calls.Add(1)
}

func (p *countingPipeline) SetExecutor(executor interfaces.Executor) {}

// S1：被抑制告警不进自动诊断（AM 路径对齐 external 路径语义）
func TestSuppressedAlertSkipsAutoDiagnosis(t *testing.T) {
	enricher := &mockEnricher{
		enriched: &alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Fingerprint: "fp-supp", Status: "firing"},
			ResourceType: "Pod", ResourceName: "p", Namespace: "default",
		},
	}
	suppressor := &mockSuppressor{
		result: &alert_models.SuppressionResult{IsSuppressed: true, SuppressionReason: "被父节点告警抑制"},
	}
	router := &mockRouter{result: &alert_models.RoutingResult{Receiver: "default"}}
	pipeline := &countingPipeline{}

	svc := NewAlertService(&mockLogger{}, nil, enricher, suppressor, router, &mockNotifier{}, &mockStorage{}, nil)
	svc.SetAutoDiagnosisPipeline(pipeline)

	payload := alert_models.WebhookPayload{
		Status: "firing",
		Alerts: []alert_models.Alert{{
			Status: "firing", Fingerprint: "fp-supp", StartsAt: time.Now(),
			Labels: map[string]string{"alertname": "TestAlert", "namespace": "default", "pod": "p"},
		}},
	}
	if _, err := svc.Process(context.Background(), &payload); err != nil {
		t.Fatalf("process: %v", err)
	}
	time.Sleep(50 * time.Millisecond) // OnAlertProcessed 在 goroutine 中调用
	if pipeline.calls.Load() != 0 {
		t.Errorf("被抑制告警不应进自动诊断，got %d calls", pipeline.calls.Load())
	}
}

// S1 回归：未被抑制告警正常进自动诊断
func TestUnsuppressedAlertEntersAutoDiagnosis(t *testing.T) {
	enricher := &mockEnricher{
		enriched: &alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Fingerprint: "fp-free", Status: "firing"},
			ResourceType: "Pod", ResourceName: "p", Namespace: "default",
		},
	}
	suppressor := &mockSuppressor{result: &alert_models.SuppressionResult{IsSuppressed: false}}
	router := &mockRouter{result: &alert_models.RoutingResult{Receiver: "default"}}
	pipeline := &countingPipeline{}

	svc := NewAlertService(&mockLogger{}, nil, enricher, suppressor, router, &mockNotifier{}, &mockStorage{}, nil)
	svc.SetAutoDiagnosisPipeline(pipeline)

	payload := alert_models.WebhookPayload{
		Status: "firing",
		Alerts: []alert_models.Alert{{
			Status: "firing", Fingerprint: "fp-free", StartsAt: time.Now(),
			Labels: map[string]string{"alertname": "TestAlert", "namespace": "default", "pod": "p"},
		}},
	}
	if _, err := svc.Process(context.Background(), &payload); err != nil {
		t.Fatalf("process: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if pipeline.calls.Load() != 1 {
		t.Errorf("未抑制告警应进自动诊断一次，got %d", pipeline.calls.Load())
	}
}

// 抑制计数按 fingerprint 去重：AM 重发同一被抑制告警只计一次；
// 恢复（非抑制状态）后再被抑制计为新事件。
func TestSuppressedCountDedupByFingerprint(t *testing.T) {
	enricher := &mockEnricher{
		enriched: &alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Fingerprint: "fp-dup", Status: "firing"},
			ResourceType: "Pod", ResourceName: "p", Namespace: "default",
		},
	}
	suppressor := &mockSuppressor{
		result: &alert_models.SuppressionResult{IsSuppressed: true, SuppressionReason: "被父节点告警抑制"},
	}
	router := &mockRouter{result: &alert_models.RoutingResult{Receiver: "default"}}
	svc := NewAlertService(&mockLogger{}, nil, enricher, suppressor, router, &mockNotifier{}, &mockStorage{}, nil)

	send := func() {
		payload := alert_models.WebhookPayload{
			Status: "firing",
			Alerts: []alert_models.Alert{{
				Status: "firing", Fingerprint: "fp-dup", StartsAt: time.Now(),
				Labels: map[string]string{"alertname": "TestAlert", "namespace": "default", "pod": "p"},
			}},
		}
		if _, err := svc.Process(context.Background(), &payload); err != nil {
			t.Fatalf("process: %v", err)
		}
	}

	send()
	send()
	send() // AM 10s 重发模拟：三次收到只计一次
	if got := svc.metrics.GetSuppressedTotal(); got != 1 {
		t.Fatalf("重复抑制应只计 1 次，got %d", got)
	}

	suppressor.result = &alert_models.SuppressionResult{IsSuppressed: false}
	send() // 恢复/不再抑制：清除去重记录
	suppressor.result = &alert_models.SuppressionResult{IsSuppressed: true, SuppressionReason: "被父节点告警抑制"}
	send() // 再被抑制：新事件
	if got := svc.metrics.GetSuppressedTotal(); got != 2 {
		t.Fatalf("恢复后再抑制应计新事件（共 2），got %d", got)
	}
}
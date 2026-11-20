package alert

import (
	"context"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

// 聚合只收纳未被抑制的 firing 告警（复审修复：此前被抑制/已恢复告警也进入分组通知）
func TestAggregator_ExcludesSuppressedAndResolved(t *testing.T) {
	newSvc := func(suppressed bool, ag *AlertAggregator) *AlertService {
		enricher := &mockEnricher{enriched: &alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Fingerprint: "fp-agg"},
			ResourceType: "Pod", ResourceName: "p1", Namespace: "default",
		}}
		suppressor := &mockSuppressor{result: &alert_models.SuppressionResult{IsSuppressed: suppressed}}
		router := &mockRouter{result: &alert_models.RoutingResult{Receiver: "default", NotifyChannel: "slack", Severity: "warning"}}
		return NewAlertService(&mockLogger{}, nil, enricher, suppressor, router, &mockNotifier{}, &mockStorage{}, ag)
	}
	payload := func(status string) *alert_models.WebhookPayload {
		return &alert_models.WebhookPayload{
			GroupKey: "g", Status: status,
			Alerts: []alert_models.Alert{{
				Fingerprint: "fp-agg", Status: status,
				Labels:   map[string]string{"alertname": "TestAlert"},
				StartsAt: time.Now(),
			}},
		}
	}

	ag := NewAlertAggregator(30 * time.Second)
	svc := newSvc(true, ag)
	if _, err := svc.Process(context.Background(), payload("firing")); err != nil {
		t.Fatal(err)
	}
	if groups := ag.Flush(); len(groups) != 0 {
		t.Fatalf("suppressed alert must not enter aggregation, got %d groups", len(groups))
	}

	ag2 := NewAlertAggregator(30 * time.Second)
	svc2 := newSvc(false, ag2)
	if _, err := svc2.Process(context.Background(), payload("resolved")); err != nil {
		t.Fatal(err)
	}
	if groups := ag2.Flush(); len(groups) != 0 {
		t.Fatalf("resolved alert must not enter aggregation, got %d groups", len(groups))
	}

	ag3 := NewAlertAggregator(30 * time.Second)
	svc3 := newSvc(false, ag3)
	if _, err := svc3.Process(context.Background(), payload("firing")); err != nil {
		t.Fatal(err)
	}
	if groups := ag3.Flush(); len(groups) != 1 {
		t.Fatalf("firing unsuppressed alert should aggregate, got %d groups", len(groups))
	}
}

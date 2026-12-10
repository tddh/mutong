package alert

import (
	"context"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
	"go.uber.org/zap"
)

type blockingEnricher struct{ release chan struct{} }

func (b *blockingEnricher) Enrich(ctx context.Context, a *alert_models.Alert) (*alert_models.EnrichedAlert, error) {
	<-b.release
	return &alert_models.EnrichedAlert{Alert: *a}, nil
}

type passSuppressor struct{}

func (passSuppressor) CheckSuppression(ctx context.Context, a *alert_models.EnrichedAlert) (*alert_models.SuppressionResult, error) {
	return &alert_models.SuppressionResult{}, nil
}

type passRouter struct{}

func (passRouter) Route(ctx context.Context, a *alert_models.EnrichedAlert) (*alert_models.RoutingResult, error) {
	return &alert_models.RoutingResult{Receiver: "default"}, nil
}

type passNotifier struct{}

func (passNotifier) Notify(ctx context.Context, a *alert_models.ProcessedAlert) error { return nil }

type deadlineLogger struct {
	mockLogger
	warn chan string
}

func (l *deadlineLogger) Warn(msg string, fields ...zap.Field) {
	select {
	case l.warn <- msg:
	default:
	}
}

// webhook 整体 deadline：worker 挂起时 Process 必须有界返回（部分结果），
// 否则 Alertmanager 通知超时丢弃 resolved（2026-12-09 事故防线）。
func TestProcessDeadlineReturnsPartial(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	lg := &deadlineLogger{warn: make(chan string, 4)}
	svc := NewAlertService(lg, nil, &blockingEnricher{release: release}, passSuppressor{}, passRouter{}, passNotifier{}, NewAlertStorage(lg), nil)

	payload := &alert_models.WebhookPayload{
		Status: "firing",
		Alerts: []alert_models.Alert{{Fingerprint: "hang-1", Status: "firing", Labels: map[string]string{"alertname": "x"}}},
	}
	start := time.Now()
	done := make(chan struct{})
	go func() {
		_, _ = svc.Process(context.Background(), payload)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(webhookProcessDeadline + 4*time.Second):
		t.Fatal("Process did not return within deadline+4s: webhook would hang and AM would drop resolved")
	}
	if elapsed := time.Since(start); elapsed < webhookProcessDeadline {
		t.Fatalf("returned too early (%v): worker was blocked, expected deadline path", elapsed)
	}
	select {
	case msg := <-lg.warn:
		if msg != "webhook process deadline exceeded, returning partial results" {
			t.Fatalf("unexpected warn: %s", msg)
		}
	default:
		t.Fatal("deadline warn not logged")
	}
}
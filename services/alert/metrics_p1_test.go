package alert

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

// errSaveStorage 保存失败但其余正常的存储 mock（验证降级继续口径）。
type errSaveStorage struct {
	mockStorage
}

func (m *errSaveStorage) Save(ctx context.Context, a *alert_models.ProcessedAlert) error {
	return errors.New("save failed")
}

func newMetricsTestService(enricher *mockEnricher, suppressor *mockSuppressor, router *mockRouter, notifier *mockNotifier, storage alert_interfaces.AlertStorage) *AlertService {
	return NewAlertService(&mockLogger{}, nil, enricher, suppressor, router, notifier, storage, nil)
}

// T2：正常路径 processed+1；各阶段失败计对应 stage 且仍计 processed（降级继续，非中断）。
func TestProcessMetrics_ProcessedAndStageErrors(t *testing.T) {
	baseProcessed := testutil.ToFloat64(alertsProcessedTotal)
	baseEnrich := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("enrich"))
	baseSuppress := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("suppress"))
	baseRoute := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("route"))
	baseSave := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("save"))
	baseNotify := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("notify"))

	okEnricher := &mockEnricher{enriched: &alert_models.EnrichedAlert{Alert: alert_models.Alert{Fingerprint: "fp-m1"}}}
	okSuppressor := &mockSuppressor{result: &alert_models.SuppressionResult{IsSuppressed: false}}
	okRouter := &mockRouter{result: &alert_models.RoutingResult{Receiver: "default", NotifyChannel: "slack", Severity: "warning"}}
	payload := &alert_models.WebhookPayload{
		GroupKey: "g", Status: "firing",
		Alerts: []alert_models.Alert{{Fingerprint: "fp-m1", Status: "firing", Labels: map[string]string{"alertname": "M"}, StartsAt: time.Now()}},
	}

	// 正常路径
	svc := newMetricsTestService(okEnricher, okSuppressor, okRouter, &mockNotifier{}, &mockStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessedTotal) - baseProcessed; got != 1 {
		t.Fatalf("正常路径 processed 应 +1，got %v", got)
	}

	// enrich 失败（降级继续）
	svc = newMetricsTestService(&mockEnricher{err: errors.New("enrich timeout")}, okSuppressor, okRouter, &mockNotifier{}, &mockStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("enrich")) - baseEnrich; got != 1 {
		t.Fatalf("enrich 失败应计 stage=enrich +1，got %v", got)
	}

	// suppress 失败
	svc = newMetricsTestService(okEnricher, &mockSuppressor{err: errors.New("suppress err")}, okRouter, &mockNotifier{}, &mockStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("suppress")) - baseSuppress; got != 1 {
		t.Fatalf("suppress 失败应计 +1，got %v", got)
	}

	// route 失败
	svc = newMetricsTestService(okEnricher, okSuppressor, &mockRouter{err: errors.New("route err")}, &mockNotifier{}, &mockStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("route")) - baseRoute; got != 1 {
		t.Fatalf("route 失败应计 +1，got %v", got)
	}

	// save 失败（仍返回 processed）
	svc = newMetricsTestService(okEnricher, okSuppressor, okRouter, &mockNotifier{}, &errSaveStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("save")) - baseSave; got != 1 {
		t.Fatalf("save 失败应计 +1，got %v", got)
	}

	// notify 失败
	svc = newMetricsTestService(okEnricher, okSuppressor, okRouter, &mockNotifier{err: errors.New("notify err")}, &mockStorage{})
	if _, err := svc.Process(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues("notify")) - baseNotify; got != 1 {
		t.Fatalf("notify 失败应计 +1，got %v", got)
	}

	// 6 次 Process 全部走完 → processed 共 +6（降级继续也计完成）
	if got := testutil.ToFloat64(alertsProcessedTotal) - baseProcessed; got != 6 {
		t.Fatalf("6 次处理（含降级）processed 应 +6，got %v", got)
	}
}

// T3：零值序列启动即存在（init 预创建），拒绝计数按 reason 落位。
func TestWebhookInvalidMetrics_ZeroSeriesAndReasons(t *testing.T) {
	for _, reason := range webhookInvalidReasons {
		if got := testutil.ToFloat64(webhookInvalidTotal.WithLabelValues(reason)); got < 0 {
			t.Fatalf("reason=%s 零值序列应存在", reason)
		}
	}
	for _, stage := range processErrorStages {
		if got := testutil.ToFloat64(alertsProcessErrorsTotal.WithLabelValues(stage)); got < 0 {
			t.Fatalf("stage=%s 零值序列应存在", stage)
		}
	}
	before := testutil.ToFloat64(webhookInvalidTotal.WithLabelValues("untrusted_ip"))
	RecordWebhookInvalid("untrusted_ip")
	if got := testutil.ToFloat64(webhookInvalidTotal.WithLabelValues("untrusted_ip")) - before; got != 1 {
		t.Fatalf("RecordWebhookInvalid 应 +1，got %v", got)
	}
}

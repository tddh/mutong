package alert

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

func reconcileTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != `ALERTS{alertstate="firing"}` {
			t.Errorf("unexpected query: %s", r.URL.Query().Get("query"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func mkFiring(fp string, labels map[string]string, processedAt time.Time) *alert_models.ProcessedAlert {
	a := &alert_models.ProcessedAlert{EnrichedAlert: alert_models.EnrichedAlert{
		Alert: alert_models.Alert{Fingerprint: fp, Status: "firing", Labels: labels},
	}}
	a.ProcessedAt = processedAt
	return a
}

// 孤儿 firing（VM 活跃集无对应身份且过宽限期）必须被标 resolved；
// 活跃集内的、宽限期内的不得动。
func TestReconcileResolvesOrphansOnly(t *testing.T) {
	srv := reconcileTestServer(t, `{"status":"success","data":{"result":[{"metric":{"alertname":"A","namespace":"ns","pod":"live","container":"c","cluster":"dg-one"}}]}}`)
	lg := &mockLogger{}
	storage := NewAlertStorage(lg)
	old := time.Now().Add(-30 * time.Minute)
	fresh := time.Now().Add(-1 * time.Minute)
	_ = storage.Save(context.Background(), mkFiring("orphan", map[string]string{"alertname": "A", "namespace": "ns", "pod": "gone", "container": "c", "cluster": "dg-one"}, old))
	_ = storage.Save(context.Background(), mkFiring("live", map[string]string{"alertname": "A", "namespace": "ns", "pod": "live", "container": "c", "cluster": "dg-one"}, old))
	_ = storage.Save(context.Background(), mkFiring("fresh", map[string]string{"alertname": "A", "namespace": "ns", "pod": "new", "container": "c", "cluster": "dg-one"}, fresh))

	r := NewAlertReconciler(lg, storage, ReconcileConfig{Enabled: true, PrometheusURL: srv.URL, IntervalSec: 60, GraceMin: 10})
	if r == nil {
		t.Fatal("reconciler nil")
	}
	n, err := r.ReconcileOnce(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("ReconcileOnce = (%d, %v), want (1, nil)", n, err)
	}
	got, _ := storage.GetAlertByFingerprint(context.Background(), "orphan")
	if got.Status != "resolved" {
		t.Fatalf("orphan status = %s, want resolved", got.Status)
	}
	for _, fp := range []string{"live", "fresh"} {
		g, _ := storage.GetAlertByFingerprint(context.Background(), fp)
		if g.Status != "firing" {
			t.Fatalf("%s status = %s, want firing", fp, g.Status)
		}
	}
}

// VM 查询失败或活跃集为空时不得标记任何告警（防误清真实 firing）。
func TestReconcileNeverClearsOnEmptyOrError(t *testing.T) {
	lg := &mockLogger{}
	for _, body := range []string{
		`{"status":"success","data":{"result":[]}}`,
		`{"status":"error"}`,
	} {
		srv := reconcileTestServer(t, body)
		storage := NewAlertStorage(lg)
		_ = storage.Save(context.Background(), mkFiring("keep", map[string]string{"alertname": "A"}, time.Now().Add(-time.Hour)))
		r := NewAlertReconciler(lg, storage, ReconcileConfig{Enabled: true, PrometheusURL: srv.URL, GraceMin: 10})
		n, _ := r.ReconcileOnce(context.Background())
		if n != 0 {
			t.Fatalf("body %s: resolved %d orphans, want 0", body, n)
		}
		g, _ := storage.GetAlertByFingerprint(context.Background(), "keep")
		if g.Status != "firing" {
			t.Fatalf("body %s: keep status = %s, want firing", body, g.Status)
		}
	}
}
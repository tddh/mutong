package api

// B 层契约测试：真实 controller + httptest，CLI client 直连，验证 envelope 与 DTO 对齐。
// 脚手架见 local://mutongctl-spec.md（B 层测试脚手架）。

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/controllers"
	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
	alert_models "gitee.com/tddh/mutong/models/alert"
	alert_svc "gitee.com/tddh/mutong/services/alert"
)

// stubAlertProcessor implements alert_interfaces.AlertProcessor with canned ProcessedAlerts.
type stubAlertProcessor struct {
	alerts []*alert_models.ProcessedAlert
}

var _ alert_interfaces.AlertProcessor = (*stubAlertProcessor)(nil)

func (s *stubAlertProcessor) Process(ctx context.Context, payload *alert_models.WebhookPayload) ([]*alert_models.ProcessedAlert, error) {
	return s.alerts, nil
}

func (s *stubAlertProcessor) ProcessExternal(ctx context.Context, a *alert_models.Alert, source *alert_models.AlertSource) ([]*alert_models.ProcessedAlert, error) {
	return s.alerts, nil
}

func (s *stubAlertProcessor) GetActiveAlerts(ctx context.Context, filters map[string]string) ([]*alert_models.ProcessedAlert, error) {
	return s.alerts, nil
}

func (s *stubAlertProcessor) GetAlertByFingerprint(ctx context.Context, fingerprint string) (*alert_models.ProcessedAlert, error) {
	for _, a := range s.alerts {
		if a.Fingerprint == fingerprint {
			return a, nil
		}
	}
	return nil, context.DeadlineExceeded
}

func contractProcessedAlert() *alert_models.ProcessedAlert {
	return &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert: alert_models.Alert{
				Fingerprint: "fp-contract-1",
				Status:      "firing",
				Labels:      map[string]string{"alertname": "HighCPU", "severity": "warning"},
				StartsAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			},
			ResourceUID:   "uid-contract-1",
			ResourceType:  "Pod",
			ResourceName:  "web-1",
			Namespace:     "default",
			NodeName:      "worker-1",
			RelatedAlerts: []string{"fp-contract-2"},
		},
		Routing: alert_models.RoutingResult{
			Severity: "critical",
			Receiver: "ops",
		},
		ProcessedAt: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC),
		RuleChainID: "default",
	}
}

func newContractEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("user_id", uint(1))
		c.Set("user_uuid", "test")
		c.Next()
	})
	return engine
}

func TestContractAlertListEnvelope(t *testing.T) {
	processor := &stubAlertProcessor{alerts: []*alert_models.ProcessedAlert{contractProcessedAlert()}}
	ctrl := controllers.NewAlertController(zap.NewNop(), processor, nil)
	engine := newContractEngine()
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	c := client.NewClient(srv.URL, "token", "test")

	// 原始 envelope：{"alerts":[...],"count":N}
	data, err := c.Do(context.Background(), "GET", "/api/v1/alerts", nil)
	if err != nil {
		t.Fatalf("GET /api/v1/alerts: %v", err)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if _, ok := envelope["alerts"]; !ok {
		t.Fatal("envelope missing 'alerts' key")
	}
	var count int
	if err := json.Unmarshal(envelope["count"], &count); err != nil || count != 1 {
		t.Fatalf("expected count=1, got %d (err=%v)", count, err)
	}

	// CLI DTO 解析：ProcessedAlert 真实字段非空
	alertAPI := NewAlertAPI(c)
	alerts, err := alertAPI.ListAlerts(AlertListFilters{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if len(alerts) != 1 {
		t.Fatalf("expected 1 alert, got %d", len(alerts))
	}
	a := alerts[0]
	if a.Fingerprint != "fp-contract-1" {
		t.Errorf("fingerprint: got %q", a.Fingerprint)
	}
	if a.ResourceUID == "" || a.ResourceType == "" || a.ResourceName == "" || a.Namespace == "" || a.NodeName == "" {
		t.Errorf("resource fields must survive round-trip: %+v", a.EnrichedAlert)
	}
	if len(a.RelatedAlerts) != 1 || a.RelatedAlerts[0] != "fp-contract-2" {
		t.Errorf("relatedAlerts lost: %+v", a.RelatedAlerts)
	}
	if a.Routing.Severity != "critical" {
		t.Errorf("routing.severity: got %q", a.Routing.Severity)
	}
}

func TestContractAlertSources(t *testing.T) {
	sources := map[string]*alert_models.AlertSource{
		"ceph": {
			Name:               "ceph",
			Type:               "ceph",
			DisplayName:        "Ceph Storage",
			EnrichmentStrategy: alert_models.StrategyNodeAffinity,
		},
	}
	ctrl := controllers.NewAlertController(zap.NewNop(), &stubAlertProcessor{}, sources)
	engine := newContractEngine()
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	alertAPI := NewAlertAPI(client.NewClient(srv.URL, "token", "test"))
	got, err := alertAPI.ListSources()
	if err != nil {
		t.Fatalf("ListSources: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 source, got %d", len(got))
	}
	if got[0].Name != "ceph" || got[0].Type != "ceph" || got[0].DisplayName != "Ceph Storage" || got[0].Strategy != "node_affinity" {
		t.Errorf("source fields mismatch: %+v", got[0])
	}
}

func TestContractAlertHealth(t *testing.T) {
	ctrl := controllers.NewAlertController(zap.NewNop(), &stubAlertProcessor{}, nil)
	engine := newContractEngine()
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	alertAPI := NewAlertAPI(client.NewClient(srv.URL, "token", "test"))
	health, err := alertAPI.Health()
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if health.Status != "healthy" {
		t.Errorf("expected status healthy, got %q", health.Status)
	}
}

func TestContractSuppressionStatusWrapper(t *testing.T) {
	// 真实抑制器提供非零配置，验证 {ruleEngine: SuppressorStatus} 包装层被正确解开。
	suppressor, err := alert_svc.NewAlertSuppressor(zap.NewNop(), nil, nil, alert_svc.SuppressionConfig{
		TimeWindowSeconds:  300,
		MaxDepth:           3,
		SeverityExceptions: []string{"critical"},
	})
	if err != nil {
		t.Fatalf("NewAlertSuppressor: %v", err)
	}
	alertService := alert_svc.NewAlertService(zap.NewNop(), nil, nil, suppressor, nil, nil, nil, nil)
	ctrl := controllers.NewStatusController(zap.NewNop(), nil, alertService, nil)
	engine := newContractEngine()
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	alertAPI := NewAlertAPI(client.NewClient(srv.URL, "token", "test"))
	status, err := alertAPI.GetSuppressionStatus()
	if err != nil {
		t.Fatalf("GetSuppressionStatus: %v", err)
	}
	if status.TimeWindowSeconds != 300 {
		t.Errorf("timeWindowSeconds: expected 300 (wrapper unwrapped), got %d", status.TimeWindowSeconds)
	}
	if status.MaxDepth != 3 {
		t.Errorf("maxDepth: expected 3, got %d", status.MaxDepth)
	}
	if len(status.SeverityExceptions) != 1 || status.SeverityExceptions[0] != "critical" {
		t.Errorf("severityExceptions: got %+v", status.SeverityExceptions)
	}
}

func TestContractSystemStatusSections(t *testing.T) {
	alertService := alert_svc.NewAlertService(zap.NewNop(), nil, nil, nil, nil, nil, nil, nil)
	ctrl := controllers.NewStatusController(zap.NewNop(), nil, alertService, nil)
	engine := newContractEngine()
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	systemAPI := NewSystemAPI(client.NewClient(srv.URL, "token", "test"))
	status, err := systemAPI.GetSystemStatus()
	if err != nil {
		t.Fatalf("GetSystemStatus: %v", err)
	}
	// diagnosis 段（diagEngine=nil 时 controller 输出默认值）
	if status.Diagnosis.LLM == nil || status.Diagnosis.Diagnosis == nil {
		t.Fatalf("diagnosis section must be populated: %+v", status.Diagnosis)
	}
	if _, ok := status.Diagnosis.LLM["configured"]; !ok {
		t.Errorf("diagnosis.llm missing 'configured': %+v", status.Diagnosis.LLM)
	}
	if _, ok := status.Diagnosis.Diagnosis["totalDiagnoses"]; !ok {
		t.Errorf("diagnosis.diagnosis missing 'totalDiagnoses': %+v", status.Diagnosis.Diagnosis)
	}
	// alerts 段：metrics 五指标 + suppression 包装内容
	if status.Alerts.Suppression == nil {
		t.Fatal("alerts.suppression must be populated")
	}
	if _, ok := status.Alerts.Suppression["ruleEngineEnabled"]; !ok {
		t.Errorf("alerts.suppression missing 'ruleEngineEnabled': %+v", status.Alerts.Suppression)
	}
	// infrastructure 段（graphDB=nil → available=false）
	if status.Infrastructure.Nebula.Available {
		t.Error("nebula.available should be false with nil graphDB")
	}
}

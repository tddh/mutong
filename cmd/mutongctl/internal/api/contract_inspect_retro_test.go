package api

// B 层契约测试：真实 controller + httptest，CLI client 直连，
// 验证 inspection/retrospective 的响应 envelope 与 DTO 解析一致。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/controllers"
	insp_model "gitee.com/tddh/mutong/models/inspection"
	retro_model "gitee.com/tddh/mutong/models/retrospective"
	insp_svc "gitee.com/tddh/mutong/services/inspection"
	retro_svc "gitee.com/tddh/mutong/services/retrospective"
)

// stubInspectionProcessor 实现 interfaces.InspectionProcessor，返回预置真实 models 数据。
type stubInspectionProcessor struct {
	results []insp_model.InspectionResult
	reports []*insp_model.InspectionReport
	trend   []insp_model.TrendPoint
}

func (s *stubInspectionProcessor) Start() error { return nil }
func (s *stubInspectionProcessor) Stop()        {}
func (s *stubInspectionProcessor) ExecuteNow(ctx context.Context) ([]insp_model.InspectionResult, error) {
	return s.results, nil
}
func (s *stubInspectionProcessor) GetLatestReport() (*insp_model.InspectionReport, error) {
	if len(s.reports) == 0 {
		return nil, fmt.Errorf("no report")
	}
	return s.reports[0], nil
}
func (s *stubInspectionProcessor) GetReportByID(id string) (*insp_model.InspectionReport, error) {
	for _, r := range s.reports {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, fmt.Errorf("report not found: %s", id)
}
func (s *stubInspectionProcessor) GetReportsByRange(start, end time.Time, limit, offset int) ([]*insp_model.InspectionReport, error) {
	return s.reports, nil
}
func (s *stubInspectionProcessor) GetTrendData(days int) ([]insp_model.TrendPoint, error) {
	return s.trend, nil
}
func (s *stubInspectionProcessor) CompareReports(a, b *insp_model.InspectionReport) *insp_model.ComparisonResult {
	return insp_svc.CompareReports(a, b)
}

func newContractSQLite(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestContractInspectionExecute(t *testing.T) {
	issue := insp_model.InspectionResult{
		RuleName:   "pod-crashloop",
		Severity:   "warning",
		Message:    "pod restarting repeatedly",
		Resources:  []string{"default/pod-1"},
		Suggestion: "check container logs",
		Timestamp:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	stub := &stubInspectionProcessor{results: []insp_model.InspectionResult{issue}}
	engine := newContractEngine()
	controllers.NewInspectionController(zap.NewNop(), stub).RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	a := NewInspectionAPI(client.NewClient(srv.URL, "token", "test"))
	result, err := a.RunInspection()
	if err != nil {
		t.Fatalf("RunInspection: %v", err)
	}
	if result.Status != "success" || result.Total != 1 {
		t.Errorf("expected {status:success,total:1}, got %+v", result)
	}
	if len(result.Results) != 1 || result.Results[0].RuleName != "pod-crashloop" {
		t.Errorf("expected results to carry real InspectionResult, got %+v", result.Results)
	}
}

func TestContractInspectionReportsWrapper(t *testing.T) {
	report := &insp_model.InspectionReport{
		ID:          "rpt-001",
		GeneratedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Issues: []insp_model.InspectionResult{{
			RuleName:  "node-pressure",
			Severity:  "critical",
			Message:   "node under disk pressure",
			Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		}},
		Summary: insp_model.ReportSummary{Total: 1, Critical: 1},
	}
	stub := &stubInspectionProcessor{reports: []*insp_model.InspectionReport{report}}
	engine := newContractEngine()
	controllers.NewInspectionController(zap.NewNop(), stub).RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	a := NewInspectionAPI(client.NewClient(srv.URL, "token", "test"))
	result, err := a.ListReports("2026-01-01T00:00:00Z", "2026-01-08T00:00:00Z", 10, 0)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	if result.Count != 1 || len(result.Reports) != 1 {
		t.Fatalf("expected {reports,count} wrapper with 1 report, got %+v", result)
	}
	got := result.Reports[0]
	if got.ID != "rpt-001" || got.Summary.Critical != 1 || len(got.Issues) != 1 || got.Issues[0].RuleName != "node-pressure" {
		t.Errorf("report fields lost in parsing: %+v", got)
	}

	// 缺 start/end 时服务端 400，CLI 层应直接拦截
	if _, err := a.ListReports("", "", 0, 0); err == nil {
		t.Error("expected error when start/end missing")
	}
}

func TestContractInspectionTrendDateCount(t *testing.T) {
	stub := &stubInspectionProcessor{trend: []insp_model.TrendPoint{
		{Date: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Count: 3},
		{Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Count: 5},
	}}
	engine := newContractEngine()
	controllers.NewInspectionController(zap.NewNop(), stub).RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	a := NewInspectionAPI(client.NewClient(srv.URL, "token", "test"))
	points, err := a.GetTrend(7)
	if err != nil {
		t.Fatalf("GetTrend: %v", err)
	}
	if len(points) != 2 || points[0].Count != 3 || points[1].Count != 5 {
		t.Fatalf("expected trend date/count points, got %+v", points)
	}
	if points[0].Date.IsZero() || !points[0].Date.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("trend date not parsed: %+v", points[0])
	}
}

func TestContractInspectionRulesLifecycle(t *testing.T) {
	db := newContractSQLite(t, &insp_model.InspectionRuleModel{})
	engine := newContractEngine()
	ctrl := controllers.NewInspectionController(zap.NewNop(), &stubInspectionProcessor{})
	ctrl.SetRuleStore(insp_svc.NewRuleStore(db))
	ctrl.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	a := NewRulesAPI(client.NewClient(srv.URL, "token", "test"))
	created, err := a.Create(insp_model.InspectionRuleModel{
		Name:        "restart-count",
		Query:       "pod.restartCount",
		CheckType:   "threshold",
		CheckConfig: `{"type":"threshold","threshold":5}`,
		Severity:    "warning",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("Create rule: %v", err)
	}
	if created.ID == 0 || created.Name != "restart-count" {
		t.Fatalf("expected created rule with ID, got %+v", created)
	}

	toggled, err := a.Toggle(created.ID, false)
	if err != nil {
		t.Fatalf("Toggle rule: %v", err)
	}
	if toggled.Status != "toggled" || toggled.Enabled {
		t.Errorf("expected {status:toggled,enabled:false}, got %+v", toggled)
	}

	rules, err := a.List()
	if err != nil {
		t.Fatalf("List rules: %v", err)
	}
	if len(rules) != 1 || rules[0].Enabled {
		t.Errorf("expected one disabled rule, got %+v", rules)
	}

	deleted, err := a.Delete(created.ID)
	if err != nil {
		t.Fatalf("Delete rule: %v", err)
	}
	if deleted.Status != "deleted" {
		t.Errorf("expected {status:deleted}, got %+v", deleted)
	}
}

func contractPostmortemReport() retro_model.PostmortemReport {
	return retro_model.PostmortemReport{
		ID:            "pm-001",
		IncidentTitle: "High CPU Incident",
		StartTime:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:       time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		Duration:      "1h",
		Severity:      "critical",
		RootCause:     retro_model.EditableField{AIGenerated: "CPU throttling", Final: "CPU throttling"},
		Resolution:    retro_model.EditableField{AIGenerated: "Scale up replicas", Final: "Scale up replicas"},
		GeneratedAt:   time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
	}
}

func newContractRetroServer(t *testing.T) (*httptest.Server, *gorm.DB) {
	t.Helper()
	db := newContractSQLite(t,
		&retro_model.PostmortemModel{},
		&retro_model.IncidentKnowledge{},
		&retro_model.PostmortemResourceLink{},
	)
	svc := retro_svc.NewService(zap.NewNop(), nil, nil, db, nil, nil)
	engine := newContractEngine()
	controllers.NewRetrospectiveController(zap.NewNop(), svc).RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv, db
}

func TestContractRetroHistoryReportJSON(t *testing.T) {
	srv, db := newContractRetroServer(t)
	report := contractPostmortemReport()
	reportJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&retro_model.PostmortemModel{
		Fingerprint: "fp-1",
		ReportJSON:  string(reportJSON),
	}).Error; err != nil {
		t.Fatal(err)
	}

	a := NewRetrospectiveAPI(client.NewClient(srv.URL, "token", "test"))
	got, err := a.Get("fp-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	// history 返回 PostmortemModel，report_json 必须二次解析成 PostmortemReport
	if got.ID != "pm-001" || got.IncidentTitle != "High CPU Incident" {
		t.Errorf("report_json not parsed into report: %+v", got)
	}
	if got.RootCause.Final != "CPU throttling" || got.Resolution.Final != "Scale up replicas" {
		t.Errorf("editable fields lost: %+v", got)
	}
}

func TestContractRetroKnowledgeResultsCount(t *testing.T) {
	srv, db := newContractRetroServer(t)
	if err := db.Create(&retro_model.IncidentKnowledge{
		Fingerprint:       "fp-1",
		FaultType:         "OOM",
		ResourceKind:      "Pod",
		RootCauseKeywords: "memory,oom",
		ResolutionSummary: "raise memory limit",
	}).Error; err != nil {
		t.Fatal(err)
	}

	a := NewRetrospectiveAPI(client.NewClient(srv.URL, "token", "test"))
	result, err := a.Search("memory", "OOM", "", "", "", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count != 1 || len(result.Results) != 1 {
		t.Fatalf("expected {results,count} wrapper with 1 hit, got %+v", result)
	}
	hit := result.Results[0]
	if hit.Fingerprint != "fp-1" || hit.FaultType != "OOM" || hit.ResolutionSummary != "raise memory limit" {
		t.Errorf("IncidentKnowledge fields lost: %+v", hit)
	}
}

func TestContractRetroUpdateAndByResource(t *testing.T) {
	srv, db := newContractRetroServer(t)
	report := contractPostmortemReport()
	reportJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&retro_model.PostmortemModel{
		Fingerprint: "fp-1",
		ReportJSON:  string(reportJSON),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&retro_model.PostmortemResourceLink{
		Fingerprint:  "fp-1",
		ResourceUID:  "uid-1",
		ResourceKind: "Pod",
		ResourceName: "pod-1",
		Namespace:    "default",
	}).Error; err != nil {
		t.Fatal(err)
	}

	a := NewRetrospectiveAPI(client.NewClient(srv.URL, "token", "test"))

	corrected := "corrected root cause"
	updated, err := a.Update("fp-1", UpdatePostmortemRequest{
		RootCause: &corrected,
		UpdatedBy: "tester",
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.RootCause.Final != corrected {
		t.Errorf("expected corrected root cause, got %+v", updated.RootCause)
	}
	if updated.Resolution.Final != "Scale up replicas" {
		t.Errorf("unset resolution must be preserved, got %+v", updated.Resolution)
	}

	byRes, err := a.ByResource("uid-1", 0)
	if err != nil {
		t.Fatalf("ByResource: %v", err)
	}
	if byRes.Count != 1 || len(byRes.Reports) != 1 || byRes.Reports[0].Fingerprint != "fp-1" {
		t.Errorf("expected {reports,count} wrapper for resource, got %+v", byRes)
	}
}

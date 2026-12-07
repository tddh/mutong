package inspect

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/inspection"
)

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func testIssue() inspection.InspectionResult {
	return inspection.InspectionResult{
		RuleName:   "pod-crashloop",
		Severity:   "warning",
		Message:    "pod restarting repeatedly",
		Resources:  []string{"default/pod-1"},
		Suggestion: "check container logs",
		Timestamp:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func testReport(id string) inspection.InspectionReport {
	issue := testIssue()
	return inspection.InspectionReport{
		ID:          id,
		GeneratedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Issues:      []inspection.InspectionResult{issue},
		Summary: inspection.ReportSummary{
			Total:      1,
			Warning:    1,
			ByCategory: map[string]int{"workload": 1},
		},
	}
}

func TestRunInspectRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/api/v1/inspection/execute" {
			t.Errorf("expected /api/v1/inspection/execute, got %s", r.URL.Path)
		}
		writeJSON(t, w, api.InspectionExecuteResult{
			Status:  "success",
			Total:   1,
			Results: []inspection.InspectionResult{testIssue()},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &RunInspectOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := runInspectRun(opts)
	if err != nil {
		t.Fatalf("runInspectRun error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{`"status": "success"`, `"total": 1`, "pod-crashloop"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
}

func TestListInspectsRun(t *testing.T) {
	var reqQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqQuery = r.URL.RawQuery
		if r.URL.Path != "/api/v1/inspection/reports" {
			t.Errorf("expected /api/v1/inspection/reports, got %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("start") == "" || q.Get("end") == "" {
			t.Errorf("start/end must be sent, got query %q", reqQuery)
		}
		writeJSON(t, w, api.InspectionReportsResult{
			Reports: []inspection.InspectionReport{testReport("rpt-001")},
			Count:   1,
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListInspectsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Limit:  5,
		Offset: 2,
		Format: "json",
	}
	err := listInspectsRun(opts)
	if err != nil {
		t.Fatalf("listInspectsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "rpt-001") {
		t.Errorf("output should contain 'rpt-001', got: %s", stdout.String())
	}
	if !strings.Contains(reqQuery, "limit=5") || !strings.Contains(reqQuery, "offset=2") {
		t.Errorf("expected limit/offset in query, got %q", reqQuery)
	}
}

func TestListInspectsRunExplicitRange(t *testing.T) {
	var reqQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqQuery = r.URL.RawQuery
		writeJSON(t, w, api.InspectionReportsResult{Reports: []inspection.InspectionReport{}, Count: 0})
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ListInspectsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Start:  "2026-01-01T00:00:00Z",
		End:    "2026-01-08T00:00:00Z",
		Format: "json",
	}
	if err := listInspectsRun(opts); err != nil {
		t.Fatalf("listInspectsRun error: %v", err)
	}
	if !strings.Contains(reqQuery, "start=2026-01-01T00%3A00%3A00Z") || !strings.Contains(reqQuery, "end=2026-01-08T00%3A00%3A00Z") {
		t.Errorf("expected explicit start/end in query, got %q", reqQuery)
	}
}

func TestGetInspectRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/inspection/reports/rpt-001" {
			t.Errorf("expected path /api/v1/inspection/reports/rpt-001, got %s", r.URL.Path)
		}
		writeJSON(t, w, testReport("rpt-001"))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetInspectOptions{
		IO:       ios,
		Client:   client.NewClient(srv.URL, "token", "test"),
		ReportID: "rpt-001",
		Format:   "json",
	}
	err := getInspectRun(opts)
	if err != nil {
		t.Fatalf("getInspectRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "rpt-001") {
		t.Errorf("output should contain 'rpt-001', got: %s", stdout.String())
	}
}

func TestCompareInspectsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedPath := "/api/v1/inspection/reports/rpt-001/compare/rpt-002"
		if r.URL.Path != expectedPath {
			t.Errorf("expected path %s, got %s", expectedPath, r.URL.Path)
		}
		writeJSON(t, w, inspection.ComparisonResult{
			NewIssues:        []inspection.InspectionResult{testIssue()},
			ResolvedIssues:   []inspection.InspectionResult{},
			PersistentIssues: []inspection.InspectionResult{},
			Trend:            "worsening",
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &CompareInspectsOptions{
		IO:      ios,
		Client:  client.NewClient(srv.URL, "token", "test"),
		Report1: "rpt-001",
		Report2: "rpt-002",
		Format:  "json",
	}
	err := compareInspectsRun(opts)
	if err != nil {
		t.Fatalf("compareInspectsRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "pod-crashloop") || !strings.Contains(out, "worsening") {
		t.Errorf("output should contain comparison fields, got: %s", out)
	}
}

func TestInspectTrendRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		writeJSON(t, w, map[string]any{
			"days": 30,
			"trend": []inspection.TrendPoint{
				{Date: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Count: 3},
			},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &InspectTrendOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Days:   30,
		Format: "json",
	}
	err := inspectTrendRun(opts)
	if err != nil {
		t.Fatalf("inspectTrendRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "2026-01-01") || !strings.Contains(out, `"count": 3`) {
		t.Errorf("output should contain date/count, got: %s", out)
	}
	expected := "/api/v1/inspection/trend?days=30"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestInspectTrendRunDefaultDays(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		writeJSON(t, w, map[string]any{"days": 7, "trend": []inspection.TrendPoint{}})
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &InspectTrendOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Days:   7,
		Format: "json",
	}
	err := inspectTrendRun(opts)
	if err != nil {
		t.Fatalf("inspectTrendRun error: %v", err)
	}
	expected := "/api/v1/inspection/trend?days=7"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestNewCmdRunInspect(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdRunInspect(f, nil)
	if cmd.Use != "run" {
		t.Errorf("expected Use 'run', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdGetInspect(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetInspect(f, nil)
	if cmd.Use != "get <id>" {
		t.Errorf("expected Use 'get <id>', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdCompareInspects(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdCompareInspects(f, nil)
	if cmd.Use != "compare <id1> <id2>" {
		t.Errorf("expected Use 'compare <id1> <id2>', got '%s'", cmd.Use)
	}
}

func TestNewCmdInspectTrend(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdInspectTrend(f, nil)
	if cmd.Use != "trend" {
		t.Errorf("expected Use 'trend', got '%s'", cmd.Use)
	}
	daysFlag := cmd.Flags().Lookup("days")
	if daysFlag == nil {
		t.Fatal("expected --days flag")
	}
}

func TestNewCmdListInspectsFlags(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdListInspects(f, nil)
	for _, name := range []string{"start", "end", "limit", "offset"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestNewCmdInspect(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	confirm := false
	cmd := NewCmdInspect(f, &confirm)
	if cmd.Use != "inspect" {
		t.Errorf("expected Use 'inspect', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 7 {
		t.Errorf("expected 7 subcommands, got %d", len(cmd.Commands()))
	}
}

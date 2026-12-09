package retro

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
	"gitee.com/tddh/mutong/models/retrospective"
)

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func testReport() retrospective.PostmortemReport {
	return retrospective.PostmortemReport{
		ID:            "pm-001",
		IncidentTitle: "High CPU Incident",
		StartTime:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:       time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		Duration:      "1h",
		Severity:      "critical",
		RootCause:     retrospective.EditableField{AIGenerated: "CPU throttling", Final: "CPU throttling"},
		Resolution:    retrospective.EditableField{AIGenerated: "Scale up replicas", Final: "Scale up replicas"},
		GeneratedAt:   time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
	}
}

func TestGenerateRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/api/v1/retrospective/postmortem/abc123" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		writeJSON(t, w, testReport())
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GenerateOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "abc123",
		Format:      "json",
	}
	err := generateRun(opts)
	if err != nil {
		t.Fatalf("generateRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "High CPU Incident") || !strings.Contains(out, "pm-001") {
		t.Errorf("output should contain incident title and report id, got: %s", out)
	}
}

func TestListRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, api.RetrospectiveListResult{
			Items: []api.PostmortemListItem{{
				Fingerprint:      "abc123",
				IncidentTitle:    "High CPU Incident",
				Severity:         "critical",
				StartTime:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				EndTime:          time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
				Duration:         "1h",
				ResourceKind:     "Pod",
				ResourceName:     "pod-1",
				Namespace:        "default",
				RootCauseSummary: "CPU throttling",
				CreatedAt:        time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
				UpdatedAt:        time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
			}},
			Total:    1,
			Page:     1,
			PageSize: 20,
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := listRun(opts)
	if err != nil {
		t.Fatalf("listRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "High CPU Incident") {
		t.Errorf("output should contain 'High CPU Incident', got: %s", stdout.String())
	}
}

func TestListRunWithFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		writeJSON(t, w, api.RetrospectiveListResult{Items: []api.PostmortemListItem{}, Total: 0, Page: 2, PageSize: 20})
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ListOptions{
		IO:           ios,
		Client:       client.NewClient(srv.URL, "token", "test"),
		Severity:     "critical",
		Page:         2,
		PageSize:     50,
		Namespace:    "prod",
		ResourceKind: "pod",
		ResourceName: "api",
		Keyword:      "cpu",
		StartTime:    "2026-01-01T00:00:00Z",
		EndTime:      "2026-01-08T00:00:00Z",
		FaultType:    "OOM",
		Format:       "json",
	}
	err := listRun(opts)
	if err != nil {
		t.Fatalf("listRun error: %v", err)
	}
	for _, want := range []string{
		"severity=critical", "page=2", "page_size=50", "namespace=prod",
		"resource_kind=Pod", "resource_name=api", "keyword=cpu",
		"start_time=2026-01-01T00%3A00%3A00Z", "end_time=2026-01-08T00%3A00%3A00Z",
		"fault_type=OOM",
	} {
		if !strings.Contains(reqURL, want) {
			t.Errorf("expected %q in query, got %q", want, reqURL)
		}
	}
}

func TestGetRun(t *testing.T) {
	report := testReport()
	reportJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/retrospective/history/abc123" {
			t.Errorf("expected history path, got %s", r.URL.Path)
		}
		writeJSON(t, w, retrospective.PostmortemModel{
			Fingerprint: "abc123",
			ReportJSON:  string(reportJSON),
			CreatedAt:   time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
			UpdatedAt:   time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "abc123",
		Format:      "json",
	}
	err = getRun(opts)
	if err != nil {
		t.Fatalf("getRun error: %v", err)
	}
	out := stdout.String()
	// report_json 二次解析后应输出报告字段而非存储模型字段
	if !strings.Contains(out, "High CPU Incident") || !strings.Contains(out, "CPU throttling") {
		t.Errorf("output should contain parsed report fields, got: %s", out)
	}
	if strings.Contains(out, "report_json") {
		t.Errorf("output should not contain raw report_json, got: %s", out)
	}
}

func TestExportRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown")
		w.Write([]byte("# Postmortem: High CPU Incident\n\n## Root Cause\nCPU throttling"))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ExportOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "abc123",
	}
	err := exportRun(opts)
	if err != nil {
		t.Fatalf("exportRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "# Postmortem") {
		t.Errorf("output should contain '# Postmortem', got: %s", stdout.String())
	}
}

func TestSearchRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, api.SearchKnowledgeResult{
			Results: []retrospective.IncidentKnowledge{{
				Fingerprint:       "abc123",
				FaultType:         "OOM",
				ResourceKind:      "Pod",
				RootCauseKeywords: "memory,oom",
				ResolutionSummary: "raise memory limit",
				CreatedAt:         time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC),
			}},
			Count: 1,
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &SearchOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Query:  "memory",
		Format: "json",
	}
	err := searchRun(opts)
	if err != nil {
		t.Fatalf("searchRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "raise memory limit") || !strings.Contains(out, `"count": 1`) {
		t.Errorf("output should contain knowledge fields and count, got: %s", out)
	}
}

func TestSearchRunWithFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		writeJSON(t, w, api.SearchKnowledgeResult{Results: []retrospective.IncidentKnowledge{}, Count: 0})
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &SearchOptions{
		IO:           ios,
		Client:       client.NewClient(srv.URL, "token", "test"),
		Query:        "cpu outage",
		FaultType:    "OOM",
		ResourceKind: "pod",
		ResourceUID:  "uid-1",
		Namespace:    "prod",
		Limit:        5,
		Format:       "json",
	}
	if err := searchRun(opts); err != nil {
		t.Fatalf("searchRun error: %v", err)
	}
	for _, want := range []string{
		"q=cpu+outage", "fault_type=OOM", "resource_kind=Pod",
		"resource_uid=uid-1", "namespace=prod", "limit=5",
	} {
		if !strings.Contains(reqURL, want) {
			t.Errorf("expected %q in query, got %q", want, reqURL)
		}
	}
}

func TestUpdateRun(t *testing.T) {
	var gotBody api.UpdatePostmortemRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		if r.URL.Path != "/api/v1/retrospective/postmortem/abc123" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		report := testReport()
		if gotBody.RootCause != nil {
			report.RootCause.Final = *gotBody.RootCause
		}
		writeJSON(t, w, report)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &UpdateOptions{
		IO:             ios,
		Client:         client.NewClient(srv.URL, "token", "test"),
		Fingerprint:    "abc123",
		RootCause:      "corrected root cause",
		LessonsLearned: []string{"add memory alerts"},
		UpdatedBy:      "tester",
		Format:         "json",
	}
	if err := updateRun(opts); err != nil {
		t.Fatalf("updateRun error: %v", err)
	}
	if gotBody.RootCause == nil || *gotBody.RootCause != "corrected root cause" {
		t.Errorf("expected root_cause pointer set, got %+v", gotBody)
	}
	if gotBody.Resolution != nil {
		t.Errorf("unset resolution must stay nil, got %v", *gotBody.Resolution)
	}
	if gotBody.UpdatedBy != "tester" {
		t.Errorf("expected updated_by tester, got %q", gotBody.UpdatedBy)
	}
	if !strings.Contains(stdout.String(), "corrected root cause") {
		t.Errorf("output should contain corrected root cause, got: %s", stdout.String())
	}
}

func TestUpdateRequiresConfirm(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	confirm := false
	cmd := NewCmdUpdate(f, &confirm, nil)
	cmd.SetArgs([]string{"abc123", "--root-cause", "x"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--confirm") {
		t.Fatalf("expected --confirm error, got %v", err)
	}
}

func TestResourceRun(t *testing.T) {
	var reqURL string
	reportJSON, err := json.Marshal(testReport())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		writeJSON(t, w, api.ResourcePostmortemsResult{
			Reports: []retrospective.PostmortemModel{{
				Fingerprint: "abc123",
				ReportJSON:  string(reportJSON),
			}},
			Count: 1,
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ResourceOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		ResourceUID: "uid-1",
		Limit:       3,
		Format:      "json",
	}
	if err := resourceRun(opts); err != nil {
		t.Fatalf("resourceRun error: %v", err)
	}
	expected := "/api/v1/retrospective/resource/uid-1/postmortems?limit=3"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
	out := stdout.String()
	if !strings.Contains(out, "abc123") || !strings.Contains(out, `"count": 1`) {
		t.Errorf("output should contain reports and count, got: %s", out)
	}
}

func TestNewCmdGenerate(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGenerate(f, nil)
	if cmd.Use != "generate <fingerprint>" {
		t.Errorf("expected Use 'generate <fingerprint>', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdList(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdList(f, nil)
	if cmd.Use != "list" {
		t.Errorf("expected Use 'list', got '%s'", cmd.Use)
	}
	for _, name := range []string{"severity", "page", "page-size", "namespace", "resource-kind", "resource-name", "keyword", "start-time", "end-time", "fault-type"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestNewCmdGet(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGet(f, nil)
	if cmd.Use != "get <fingerprint>" {
		t.Errorf("expected Use 'get <fingerprint>', got '%s'", cmd.Use)
	}
}

func TestNewCmdExport(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdExport(f, nil)
	if cmd.Use != "export <fingerprint>" {
		t.Errorf("expected Use 'export <fingerprint>', got '%s'", cmd.Use)
	}
}

func TestNewCmdSearch(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdSearch(f, nil)
	if cmd.Use != "search <query>" {
		t.Errorf("expected Use 'search <query>', got '%s'", cmd.Use)
	}
	for _, name := range []string{"fault-type", "resource-kind", "resource-uid", "namespace", "limit"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestNewCmdRetro(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	confirm := false
	cmd := NewCmdRetro(f, &confirm)
	if cmd.Use != "retro" {
		t.Errorf("expected Use 'retro', got '%s'", cmd.Use)
	}
	names := map[string]bool{}
	for _, sub := range cmd.Commands() {
		names[sub.Name()] = true
	}
	for _, want := range []string{"generate", "list", "get", "export", "search", "timeline", "causal-chain", "update", "revisions", "resource"} {
		if !names[want] {
			t.Errorf("missing retro subcommand %q", want)
		}
	}
}

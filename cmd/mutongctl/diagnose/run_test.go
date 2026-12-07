package diagnose

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/diagnosis"
)

func TestRunDiagnosisRun(t *testing.T) {
	var reqMethod, reqPath string
	var reqBody diagnosis.DiagnosisRequest
	payload, err := json.Marshal(diagnosis.DiagnosisResult{
		ID:        "diag-001",
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Summary:   "CPU throttling detected on pod nginx-abc",
		RootCauses: []diagnosis.RootCause{
			{ResourceType: "Pod", ResourceName: "nginx-abc", Namespace: "default", Confidence: 0.9, Evidence: []string{"cpu throttling"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqMethod = r.Method
		reqPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &RunDiagnosisOptions{
		IO:           ios,
		Client:       client.NewClient(srv.URL, "token", "test"),
		Fingerprint:  "fp-123",
		Namespace:    "default",
		ResourceKind: "pod",
		ResourceName: "nginx-abc",
		AlertName:    "CPUThrottling",
		Severity:     "warning",
		Query:        "why is the pod slow",
		Format:       "json",
	}
	if err := runDiagnosisRun(opts); err != nil {
		t.Fatalf("runDiagnosisRun error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"diag-001", "root_causes", "nginx-abc"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
	if reqMethod != "POST" {
		t.Errorf("expected POST, got %s", reqMethod)
	}
	if reqPath != "/api/v1/diagnosis/run" {
		t.Errorf("expected /api/v1/diagnosis/run, got %s", reqPath)
	}
	// 请求体是完整 DiagnosisRequest：fingerprint 之外的字段也要透传，kind 规范化。
	if reqBody.Fingerprint != "fp-123" || reqBody.Namespace != "default" ||
		reqBody.ResourceKind != "Pod" || reqBody.ResourceName != "nginx-abc" ||
		reqBody.AlertName != "CPUThrottling" || reqBody.Severity != "warning" ||
		reqBody.Query != "why is the pod slow" {
		t.Errorf("server received unexpected request body: %+v", reqBody)
	}
}

func TestRerunDiagnosisRun(t *testing.T) {
	var reqPath string
	payload, err := json.Marshal(diagnosis.DiagnosisResult{ID: "diag-002", Summary: "fresh diagnosis"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &RunDiagnosisOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "fp-123",
		Format:      "json",
	}
	if err := rerunDiagnosisRun(opts); err != nil {
		t.Fatalf("rerunDiagnosisRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "diag-002") {
		t.Errorf("output should contain 'diag-002', got: %s", stdout.String())
	}
	if reqPath != "/api/v1/diagnosis/rerun" {
		t.Errorf("expected /api/v1/diagnosis/rerun, got %s", reqPath)
	}
}

func TestDiagnosisStatusRun(t *testing.T) {
	var reqPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"llm":{"configured":true},"diagnosis":{"totalDiagnoses":10}}`))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &DiagnosisStatusOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := diagnosisStatusRun(opts)
	if err != nil {
		t.Fatalf("diagnosisStatusRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "totalDiagnoses") {
		t.Errorf("output should contain 'totalDiagnoses', got: %s", stdout.String())
	}
	if reqPath != "/api/v1/diagnosis/status" {
		t.Errorf("expected /api/v1/diagnosis/status, got %s", reqPath)
	}
}

func TestNewCmdRunDiagnosis(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdRunDiagnosis(f, nil)
	if cmd.Use != "run" {
		t.Errorf("expected Use 'run', got '%s'", cmd.Use)
	}
	for _, name := range []string{"fingerprint", "namespace", "resource-kind", "resource-name", "alert-name", "severity", "query", "output"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestNewCmdRerunDiagnosis(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdRerunDiagnosis(f, nil)
	if cmd.Flags().Lookup("fingerprint") == nil {
		t.Fatal("expected --fingerprint flag")
	}
	if cmd.Flags().Lookup("query") == nil {
		t.Fatal("expected --query flag")
	}
}

func TestNewCmdDiagnosisStatus(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdDiagnosisStatus(f, nil)
	if cmd.Use != "status" {
		t.Errorf("expected Use 'status', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdDiagnose(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdDiagnose(f)
	if cmd.Use != "diagnose" {
		t.Errorf("expected Use 'diagnose', got '%s'", cmd.Use)
	}
	want := map[string]bool{"run": false, "rerun": false, "tools": false, "mcp": false, "chat": false, "status": false}
	for _, sub := range cmd.Commands() {
		name := strings.Fields(sub.Use)[0]
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected subcommand %q", name)
		}
		want[name] = true
	}
	for name, found := range want {
		if !found {
			t.Errorf("missing subcommand %q", name)
		}
	}
}

func TestRunDiagnosisRunError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &RunDiagnosisOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "fp-err",
		Format:      "json",
	}
	err := runDiagnosisRun(opts)
	if err == nil {
		t.Fatal("expected error for 500 response, got nil")
	}
}

package logs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/interfaces"
)

// logEntriesJSON marshals real server-side log entries as the response payload.
func logEntriesJSON(t *testing.T, entries []interfaces.LogEntry) []byte {
	t.Helper()
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal log entries: %v", err)
	}
	return data
}

func TestPodLogsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(logEntriesJSON(t, []interfaces.LogEntry{
			{Timestamp: "2026-01-01T00:00:00Z", Pod: "nginx", Namespace: "default", Container: "nginx", Message: "Server started", Level: "info"},
			{Timestamp: "2026-01-01T00:01:00Z", Pod: "nginx", Namespace: "default", Container: "nginx", Message: "Request served", Level: "info"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &PodLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Pod:       "nginx",
		Namespace: "default",
		Format:    "json",
	}
	err := podLogsRun(opts)
	if err != nil {
		t.Fatalf("podLogsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "Server started") {
		t.Errorf("output should contain 'Server started', got: %s", stdout.String())
	}
}

func TestPodLogsRunWithTail(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &PodLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Pod:       "nginx",
		Namespace: "default",
		Container: "nginx",
		Since:     "1h",
		Tail:      100,
		Format:    "json",
	}
	err := podLogsRun(opts)
	if err != nil {
		t.Fatalf("podLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/pod?container=nginx&name=nginx&namespace=default&since=60&tail=100"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestSearchLogsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(logEntriesJSON(t, []interfaces.LogEntry{
			{Timestamp: "2026-01-01T00:00:00Z", Pod: "api", Namespace: "prod", Container: "api", Message: "error connecting to database", Level: "error"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &SearchLogsOptions{
		IO:      ios,
		Client:  client.NewClient(srv.URL, "token", "test"),
		Keyword: "database",
		Format:  "json",
	}
	err := searchLogsRun(opts)
	if err != nil {
		t.Fatalf("searchLogsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "connecting to database") {
		t.Errorf("output should contain 'connecting to database', got: %s", stdout.String())
	}
}

func TestSearchLogsRunWithFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &SearchLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Keyword:   "timeout",
		Namespace: "prod",
		Since:     "1h",
		Max:       200,
		Format:    "json",
	}
	err := searchLogsRun(opts)
	if err != nil {
		t.Fatalf("searchLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/search?max=200&namespace=prod&query=timeout&since=60"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestErrorLogsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(logEntriesJSON(t, []interfaces.LogEntry{
			{Timestamp: "2026-01-01T00:00:00Z", Pod: "worker", Namespace: "default", Container: "worker", Message: "OOMKilled", Level: "error"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ErrorLogsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := errorLogsRun(opts)
	if err != nil {
		t.Fatalf("errorLogsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "OOMKilled") {
		t.Errorf("output should contain 'OOMKilled', got: %s", stdout.String())
	}
}

func TestErrorLogsRunWithFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ErrorLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Namespace: "staging",
		Since:     "30m",
		Format:    "json",
	}
	err := errorLogsRun(opts)
	if err != nil {
		t.Fatalf("errorLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/errors?namespace=staging&since=30"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestErrorLogsRunNoFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ErrorLogsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := errorLogsRun(opts)
	if err != nil {
		t.Fatalf("errorLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/errors"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestWarnLogsRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(logEntriesJSON(t, []interfaces.LogEntry{
			{Timestamp: "2026-01-01T00:00:00Z", Pod: "worker", Namespace: "staging", Container: "worker", Message: "disk pressure", Level: "warn"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &WarnLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Namespace: "staging",
		Since:     "2h",
		Format:    "json",
	}
	err := warnLogsRun(opts)
	if err != nil {
		t.Fatalf("warnLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/warn?namespace=staging&since=120"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
	if !strings.Contains(stdout.String(), "disk pressure") {
		t.Errorf("output should contain 'disk pressure', got: %s", stdout.String())
	}
}

func TestInfoLogsRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(logEntriesJSON(t, []interfaces.LogEntry{
			{Timestamp: "2026-01-01T00:00:00Z", Pod: "api", Namespace: "prod", Container: "api", Message: "ready", Level: "info"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &InfoLogsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Namespace: "prod",
		Since:     "1d",
		Format:    "json",
	}
	err := infoLogsRun(opts)
	if err != nil {
		t.Fatalf("infoLogsRun error: %v", err)
	}
	expected := "/api/v1/logs/info?namespace=prod&since=1440"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
	if !strings.Contains(stdout.String(), "ready") {
		t.Errorf("output should contain 'ready', got: %s", stdout.String())
	}
}

func TestNewCmdLogsPod(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdLogsPod(f, nil)
	if cmd.Use != "pod <name>" {
		t.Errorf("expected Use 'pod <name>', got '%s'", cmd.Use)
	}
	for _, name := range []string{"namespace", "tail", "container", "since", "output"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("expected --%s flag", name)
		}
	}
	if ann := cmd.Flags().Lookup("namespace").Annotations["cobra_annotation_bash_completion_one_required_flag"]; len(ann) == 0 {
		t.Error("expected --namespace to be marked required")
	}
}

func TestNewCmdLogsPodRequiresNamespace(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdLogsPod(f, func(*PodLogsOptions) error { return nil })
	cmd.SetArgs([]string{"nginx"})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err == nil {
		t.Error("expected error when --namespace is missing")
	}
}

func TestNewCmdLogsSearch(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdLogsSearch(f, nil)
	if cmd.Use != "search <keyword>" {
		t.Errorf("expected Use 'search <keyword>', got '%s'", cmd.Use)
	}
	for _, name := range []string{"since", "max"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("expected --%s flag", name)
		}
	}
}

func TestNewCmdLogsErrors(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdLogsErrors(f, nil)
	if cmd.Use != "errors" {
		t.Errorf("expected Use 'errors', got '%s'", cmd.Use)
	}
	sinceFlag := cmd.Flags().Lookup("since")
	if sinceFlag == nil {
		t.Fatal("expected --since flag")
	}
}

func TestNewCmdLogs(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdLogs(f)
	if cmd.Use != "logs" {
		t.Errorf("expected Use 'logs', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 5 {
		t.Errorf("expected 5 subcommands, got %d", len(cmd.Commands()))
	}
}

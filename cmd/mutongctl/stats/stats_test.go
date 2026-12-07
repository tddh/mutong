package stats

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

func TestGetOverviewRun(t *testing.T) {
	// Payload built from the real DTO mirroring controllers/stats_controller.go GetOverview.
	overview := api.Overview{
		Resources:  map[string]int{"pods": 150, "nodes": 8, "services": 30, "deployments": 45, "total": 233},
		Alerts:     api.OverviewAlertCounts{Active: 2, Suppressed: 5},
		Inspection: api.OverviewInspectionCounts{Issues: 7},
	}
	payload, err := json.Marshal(overview)
	if err != nil {
		t.Fatalf("marshal overview: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetOverviewOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = getOverviewRun(opts)
	if err != nil {
		t.Fatalf("getOverviewRun error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"resources", "pods", "suppressed", "issues"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
}

func TestSyncStatsRun(t *testing.T) {
	payload, err := json.Marshal(api.SyncResult{Status: "sync started"})
	if err != nil {
		t.Fatalf("marshal sync result: %v", err)
	}
	var reqURL, reqMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		reqMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &SyncStatsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = syncStatsRun(opts)
	if err != nil {
		t.Fatalf("syncStatsRun error: %v", err)
	}
	if reqMethod != "POST" {
		t.Errorf("expected POST, got %s", reqMethod)
	}
	if reqURL != "/api/v1/stats/sync" {
		t.Errorf("expected URL /api/v1/stats/sync, got %s", reqURL)
	}
	if !strings.Contains(stdout.String(), "sync started") {
		t.Errorf("output should contain 'sync started', got: %s", stdout.String())
	}
}

func TestSyncStatsRunError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &SyncStatsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := syncStatsRun(opts)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestResourceTotalRun(t *testing.T) {
	payload, err := json.Marshal(api.ResourceTotal{Total: 233})
	if err != nil {
		t.Fatalf("marshal resource total: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ResourceTotalOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	if err := resourceTotalRun(opts); err != nil {
		t.Fatalf("resourceTotalRun error: %v", err)
	}
	if reqURL != "/api/v1/stats/resource-total" {
		t.Errorf("expected URL /api/v1/stats/resource-total, got %s", reqURL)
	}
	if !strings.Contains(stdout.String(), "233") {
		t.Errorf("output should contain '233', got: %s", stdout.String())
	}
}

func TestBackfillRun(t *testing.T) {
	payload, err := json.Marshal(api.SyncResult{Status: "backfill started"})
	if err != nil {
		t.Fatalf("marshal backfill result: %v", err)
	}
	var reqURL, reqMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		reqMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &BackfillOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	if err := backfillRun(opts); err != nil {
		t.Fatalf("backfillRun error: %v", err)
	}
	if reqMethod != "POST" {
		t.Errorf("expected POST, got %s", reqMethod)
	}
	if reqURL != "/api/v1/stats/backfill-relationships" {
		t.Errorf("expected URL /api/v1/stats/backfill-relationships, got %s", reqURL)
	}
	if !strings.Contains(stdout.String(), "backfill started") {
		t.Errorf("output should contain 'backfill started', got: %s", stdout.String())
	}
}

func TestNewCmdGetOverview(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetOverview(f, nil)
	if cmd.Use != "overview" {
		t.Errorf("expected Use 'overview', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdSyncStats(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdSyncStats(f, nil)
	if cmd.Use != "sync" {
		t.Errorf("expected Use 'sync', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdResourceTotal(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdResourceTotal(f, nil)
	if cmd.Use != "total" {
		t.Errorf("expected Use 'total', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdBackfill(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdBackfill(f, nil)
	if cmd.Use != "backfill" {
		t.Errorf("expected Use 'backfill', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdStats(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdStats(f)
	if cmd.Use != "stats" {
		t.Errorf("expected Use 'stats', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 4 {
		t.Errorf("expected 4 subcommands, got %d", len(cmd.Commands()))
	}
}

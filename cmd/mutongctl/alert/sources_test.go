package alert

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

func TestSourcesRun(t *testing.T) {
	sources := []api.AlertSourceInfo{
		{Name: "ceph", Type: "ceph", DisplayName: "Ceph Storage", Strategy: "node_affinity"},
	}
	payload, err := json.Marshal(map[string]any{"sources": sources, "count": len(sources)})
	if err != nil {
		t.Fatalf("marshal sources: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &SourcesOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	if err := sourcesRun(opts); err != nil {
		t.Fatalf("sourcesRun error: %v", err)
	}
	if reqURL != "/api/v1/alerts/sources" {
		t.Errorf("expected URL /api/v1/alerts/sources, got %s", reqURL)
	}
	out := stdout.String()
	if !strings.Contains(out, "ceph") || !strings.Contains(out, "node_affinity") {
		t.Errorf("output should contain source name and strategy, got: %s", out)
	}
}

func TestHealthRun(t *testing.T) {
	payload, err := json.Marshal(api.AlertHealth{Status: "healthy"})
	if err != nil {
		t.Fatalf("marshal health: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &HealthOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	if err := healthRun(opts); err != nil {
		t.Fatalf("healthRun error: %v", err)
	}
	if reqURL != "/api/v1/alerts/health" {
		t.Errorf("expected URL /api/v1/alerts/health, got %s", reqURL)
	}
	if !strings.Contains(stdout.String(), "healthy") {
		t.Errorf("output should contain 'healthy', got: %s", stdout.String())
	}
}

func TestNewCmdSources(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdSources(f, nil)
	if cmd.Use != "sources" {
		t.Errorf("expected Use 'sources', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdHealth(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdHealth(f, nil)
	if cmd.Use != "health" {
		t.Errorf("expected Use 'health', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

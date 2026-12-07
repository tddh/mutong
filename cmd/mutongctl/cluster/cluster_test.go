package cluster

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
)

func TestListClustersRun(t *testing.T) {
	// Payload built from the real DTO mirroring controllers/cluster_controller.go ClusterInfo.
	clusters := []api.Cluster{
		{
			Name:            "prod-cluster",
			Region:          "cn-north",
			Context:         "prod-context",
			Endpoint:        "https://prod.example:6443",
			Status:          "healthy",
			Enable:          true,
			LastHealthCheck: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		},
	}
	payload, err := json.Marshal(map[string]any{"clusters": clusters, "count": len(clusters)})
	if err != nil {
		t.Fatalf("marshal clusters: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListClustersOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = listClustersRun(opts)
	if err != nil {
		t.Fatalf("listClustersRun error: %v", err)
	}
	if reqURL != "/api/v1/clusters" {
		t.Errorf("expected URL /api/v1/clusters (no trailing slash), got %s", reqURL)
	}
	out := stdout.String()
	for _, want := range []string{"prod-cluster", "cn-north", "prod-context", "last_health_check"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
}

func TestGetClusterHealthRun(t *testing.T) {
	payload, err := json.Marshal(api.ClusterHealth{Name: "prod-cluster", Status: "healthy"})
	if err != nil {
		t.Fatalf("marshal health: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetClusterHealthOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Name:   "prod-cluster",
		Format: "json",
	}
	err = getClusterHealthRun(opts)
	if err != nil {
		t.Fatalf("getClusterHealthRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "healthy") {
		t.Errorf("output should contain 'healthy', got: %s", stdout.String())
	}
}

func TestGetClusterHealthRunUnhealthy(t *testing.T) {
	payload, err := json.Marshal(api.ClusterHealth{
		Name:   "prod-cluster",
		Status: "unhealthy",
		Error:  "connection refused",
	})
	if err != nil {
		t.Fatalf("marshal health: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetClusterHealthOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Name:   "prod-cluster",
		Format: "json",
	}
	if err := getClusterHealthRun(opts); err != nil {
		t.Fatalf("getClusterHealthRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "unhealthy") || !strings.Contains(out, "connection refused") {
		t.Errorf("output should contain unhealthy status and error, got: %s", out)
	}
}

func TestGetClusterStatsRun(t *testing.T) {
	payload, err := json.Marshal(api.ClusterStats{
		Cluster: "prod-cluster",
		Stats:   map[string]int{"nodes": 5, "pods": 120},
	})
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetClusterStatsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Name:   "prod-cluster",
		Format: "json",
	}
	err = getClusterStatsRun(opts)
	if err != nil {
		t.Fatalf("getClusterStatsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "prod-cluster") {
		t.Errorf("output should contain 'prod-cluster', got: %s", stdout.String())
	}
}

func TestNewCmdListClusters(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdListClusters(f, nil)
	if cmd.Use != "list" {
		t.Errorf("expected Use 'list', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdGetClusterHealth(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetClusterHealth(f, nil)
	if cmd.Use != "health <name>" {
		t.Errorf("expected Use 'health <name>', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdGetClusterStats(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetClusterStats(f, nil)
	if cmd.Use != "stats <name>" {
		t.Errorf("expected Use 'stats <name>', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdCluster(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdCluster(f)
	if cmd.Use != "cluster" {
		t.Errorf("expected Use 'cluster', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 3 {
		t.Errorf("expected 3 subcommands, got %d", len(cmd.Commands()))
	}
}

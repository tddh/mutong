package topo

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

func TestTopoGetRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		graph := api.TopoGraph{
			Nodes:      []api.TopoGraphNode{{ID: "uid-1", Label: "nginx", Kind: "Pod", Namespace: "default"}},
			Edges:      []api.TopoEdge{{Source: "uid-1", Target: "uid-2", Label: "BelongsTo"}},
			TotalCount: 2,
		}
		json.NewEncoder(w).Encode(graph)
	}))
	defer srv.Close()

	ios, stdout, stderr := iostreams.Test()
	opts := &TopoGetOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		UID:    "uid-1",
		Depth:  2,
		Format: "json",
	}
	err := topoGetRun(opts)
	if err != nil {
		t.Fatalf("topoGetRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "uid-1") {
		t.Errorf("output should contain 'uid-1', got: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "showing 1 of 2 nodes") {
		t.Errorf("expected truncation hint on stderr, got: %s", stderr.String())
	}
}

func TestTopoGetRunURL(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(api.TopoGraph{})
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &TopoGetOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		UID:    "uid-abc",
		Depth:  3,
		Format: "json",
	}
	err := topoGetRun(opts)
	if err != nil {
		t.Fatalf("topoGetRun error: %v", err)
	}
	expected := "/api/v1/k8s/resources/graph/search?depth=3&resourceId=uid-abc"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestTopoSearchRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		// Payload mirrors SuggestResources' map literal (id/label/kind/namespace).
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "uid-1", "label": "nginx", "kind": "Pod", "namespace": "default"},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &TopoSearchOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Kind:   "Pod",
		Name:   "nginx",
		Format: "json",
	}
	err := topoSearchRun(opts)
	if err != nil {
		t.Fatalf("topoSearchRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "nginx") {
		t.Errorf("output should contain 'nginx', got: %s", stdout.String())
	}
	expected := "/api/v1/k8s/resources/graph/suggest?q=nginx"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestTopoSearchRunKindFilter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "uid-1", "label": "nginx", "kind": "Pod", "namespace": "default"},
			{"id": "uid-2", "label": "nginx", "kind": "Service", "namespace": "default"},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &TopoSearchOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Kind:   "pod",
		Name:   "nginx",
		Format: "json",
	}
	err := topoSearchRun(opts)
	if err != nil {
		t.Fatalf("topoSearchRun error: %v", err)
	}
	if strings.Contains(stdout.String(), "uid-2") {
		t.Errorf("kind filter should drop Service match, got: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "uid-1") {
		t.Errorf("kind filter should keep Pod match, got: %s", stdout.String())
	}
}

func TestTopoSearchRunRequiresName(t *testing.T) {
	ios, _, _ := iostreams.Test()
	opts := &TopoSearchOptions{
		IO:     ios,
		Client: client.NewClient("http://localhost", "token", "test"),
		Kind:   "Pod",
		Format: "json",
	}
	if err := topoSearchRun(opts); err == nil {
		t.Fatal("expected error when --name is empty")
	}
}

func TestTopoSuggestRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "uid-1", "label": "nginx", "kind": "Pod", "namespace": "default"},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &TopoSuggestOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Query:     "ngi",
		Namespace: "default",
		Format:    "json",
	}
	if err := topoSuggestRun(opts); err != nil {
		t.Fatalf("topoSuggestRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "nginx") {
		t.Errorf("output should contain 'nginx', got: %s", stdout.String())
	}
	expected := "/api/v1/k8s/resources/graph/suggest?namespace=default&q=ngi"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestTopoDefineRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		// Shape mirrors GetResourceDefine result map.
		json.NewEncoder(w).Encode(map[string]any{"resource_define": "{\"kind\":\"Pod\"}"})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &TopoDefineOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		UID:    "uid-1",
		Format: "json",
	}
	if err := topoDefineRun(opts); err != nil {
		t.Fatalf("topoDefineRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "resource_define") {
		t.Errorf("output should contain resource_define, got: %s", stdout.String())
	}
	expected := "/api/v1/k8s/resources/graph/resource-define?resourceId=uid-1"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestNewCmdTopoGet(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdTopoGet(f, nil)
	if cmd.Use != "get <uid>" {
		t.Errorf("expected Use 'get <uid>', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("depth") == nil {
		t.Fatal("expected --depth flag")
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdTopoSearch(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdTopoSearch(f, nil)
	if cmd.Use != "search" {
		t.Errorf("expected Use 'search', got '%s'", cmd.Use)
	}
	if cmd.Flags().Lookup("kind") == nil {
		t.Fatal("expected --kind flag")
	}
	if cmd.Flags().Lookup("name") == nil {
		t.Fatal("expected --name flag")
	}
	if cmd.Flags().Lookup("output") == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdTopo(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdTopo(f)
	if cmd.Use != "topo" {
		t.Errorf("expected Use 'topo', got '%s'", cmd.Use)
	}
	want := map[string]bool{"get": false, "search": false, "suggest": false, "edges": false, "metadata": false, "define": false}
	for _, sub := range cmd.Commands() {
		name := strings.Fields(sub.Use)[0]
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected subcommand %q", name)
		}
		want[name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing subcommand %q", name)
		}
	}
}

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

func TestListPods(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("expected GET, got %s", r.Method)
		}
		resources := []K8sResource{
			{UID: "uid-1", Name: "nginx", Kind: "Pod", Namespace: "default", APIVersion: "v1"},
			{UID: "uid-2", Name: "redis", Kind: "Pod", Namespace: "default", APIVersion: "v1"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources, TotalCount: 2})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	pods, total, err := api.ListPods("", Page{})
	if err != nil {
		t.Fatalf("ListPods error: %v", err)
	}
	if len(pods) != 2 {
		t.Fatalf("expected 2 pods, got %d", len(pods))
	}
	if total != 2 {
		t.Errorf("expected totalCount 2, got %d", total)
	}
	if pods[0].Name != "nginx" {
		t.Errorf("expected first pod name 'nginx', got '%s'", pods[0].Name)
	}
	if pods[0].APIVersion != "v1" {
		t.Errorf("expected apiVersion 'v1', got '%s'", pods[0].APIVersion)
	}
}

func TestListPodsWithNamespace(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(graphNodesResponse{})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, _, err := api.ListPods("kube-system", Page{})
	if err != nil {
		t.Fatalf("ListPods error: %v", err)
	}
	expected := "/api/v1/k8s/resources/graph/nodes?kind=Pod&namespace=kube-system"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestListPodsPage(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(graphNodesResponse{TotalCount: 124})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, total, err := api.ListPods("default", Page{Page: 2, PageSize: 20})
	if err != nil {
		t.Fatalf("ListPods error: %v", err)
	}
	if total != 124 {
		t.Errorf("expected totalCount 124, got %d", total)
	}
	expected := "/api/v1/k8s/resources/graph/nodes?kind=Pod&namespace=default&page=2&pageSize=20"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestListNodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "node-1", Name: "worker-1", Kind: "Node", APIVersion: "v1"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources, TotalCount: 1})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	nodes, _, err := api.ListNodes(Page{})
	if err != nil {
		t.Fatalf("ListNodes error: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	if nodes[0].Name != "worker-1" {
		t.Errorf("expected node name 'worker-1', got '%s'", nodes[0].Name)
	}
}

func TestListDeployments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "dep-1", Name: "api-server", Kind: "Deployment", Namespace: "default", APIVersion: "apps/v1", Group: "apps"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	deps, _, err := api.ListDeployments("default", Page{})
	if err != nil {
		t.Fatalf("ListDeployments error: %v", err)
	}
	if len(deps) != 1 {
		t.Fatalf("expected 1 deployment, got %d", len(deps))
	}
	if deps[0].Name != "api-server" {
		t.Errorf("expected deployment name 'api-server', got '%s'", deps[0].Name)
	}
	if deps[0].Group != "apps" {
		t.Errorf("expected group 'apps', got '%s'", deps[0].Group)
	}
}

func TestListStatefulSets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "sts-1", Name: "postgres", Kind: "StatefulSet", Namespace: "default"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	sts, _, err := api.ListStatefulSets("default", Page{})
	if err != nil {
		t.Fatalf("ListStatefulSets error: %v", err)
	}
	if len(sts) != 1 {
		t.Fatalf("expected 1 statefulset, got %d", len(sts))
	}
	if sts[0].Name != "postgres" {
		t.Errorf("expected statefulset name 'postgres', got '%s'", sts[0].Name)
	}
}

func TestListDaemonSets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "ds-1", Name: "node-exporter", Kind: "DaemonSet", Namespace: "monitoring"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	ds, _, err := api.ListDaemonSets("monitoring", Page{})
	if err != nil {
		t.Fatalf("ListDaemonSets error: %v", err)
	}
	if len(ds) != 1 {
		t.Fatalf("expected 1 daemonset, got %d", len(ds))
	}
	if ds[0].Name != "node-exporter" {
		t.Errorf("expected daemonset name 'node-exporter', got '%s'", ds[0].Name)
	}
}

func TestListServices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "svc-1", Name: "kubernetes", Kind: "Service", Namespace: "default"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	svcs, _, err := api.ListServices("default", Page{})
	if err != nil {
		t.Fatalf("ListServices error: %v", err)
	}
	if len(svcs) != 1 {
		t.Fatalf("expected 1 service, got %d", len(svcs))
	}
	if svcs[0].Name != "kubernetes" {
		t.Errorf("expected service name 'kubernetes', got '%s'", svcs[0].Name)
	}
}

func TestGetPod(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "uid-1", Name: "nginx", Kind: "Pod", Namespace: "default", APIVersion: "v1"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	pod, err := api.GetPod("nginx", "default")
	if err != nil {
		t.Fatalf("GetPod error: %v", err)
	}
	if pod.Name != "nginx" {
		t.Errorf("expected name 'nginx', got '%s'", pod.Name)
	}
	if pod.APIVersion != "v1" {
		t.Errorf("expected apiVersion 'v1', got '%s'", pod.APIVersion)
	}
}

func TestGetPodNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(graphNodesResponse{})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, err := api.GetPod("nonexistent", "default")
	if err == nil {
		t.Fatal("expected error for missing pod, got nil")
	}
}

func TestGetNode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resources := []K8sResource{
			{UID: "node-1", Name: "worker-1", Kind: "Node", APIVersion: "v1"},
		}
		json.NewEncoder(w).Encode(graphNodesResponse{Nodes: resources})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	node, err := api.GetNode("worker-1")
	if err != nil {
		t.Fatalf("GetNode error: %v", err)
	}
	if node.Name != "worker-1" {
		t.Errorf("expected name 'worker-1', got '%s'", node.Name)
	}
}

func TestGetNodeNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(graphNodesResponse{})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, err := api.GetNode("nonexistent")
	if err == nil {
		t.Fatal("expected error for missing node, got nil")
	}
}

func TestTopoGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		graph := TopoGraph{
			Nodes:      []TopoGraphNode{{ID: "uid-1", Label: "nginx", Kind: "Pod", Namespace: "default"}},
			Edges:      []TopoEdge{{Source: "uid-1", Target: "uid-2", Label: "BelongsTo"}},
			TotalCount: 2,
		}
		json.NewEncoder(w).Encode(graph)
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	graph, err := api.TopoGet("uid-1", 2)
	if err != nil {
		t.Fatalf("TopoGet error: %v", err)
	}
	if len(graph.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(graph.Nodes))
	}
	if graph.Nodes[0].Label != "nginx" {
		t.Errorf("expected label 'nginx', got '%s'", graph.Nodes[0].Label)
	}
	if len(graph.Edges) != 1 {
		t.Fatalf("expected 1 edge, got %d", len(graph.Edges))
	}
	if graph.Edges[0].Source != "uid-1" {
		t.Errorf("expected source 'uid-1', got '%s'", graph.Edges[0].Source)
	}
	if graph.TotalCount != 2 {
		t.Errorf("expected totalCount 2, got %d", graph.TotalCount)
	}
}

func TestTopoGetURL(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(TopoGraph{})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, err := api.TopoGet("uid-abc", 5)
	if err != nil {
		t.Fatalf("TopoGet error: %v", err)
	}
	expected := "/api/v1/k8s/resources/graph/search?depth=5&resourceId=uid-abc"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

// Suggest responses are bare arrays. The server currently emits id/label keys
// (services/getResource.go:383-388); the documented shape is uid/name. Both
// must decode into Suggestion.
func TestSuggestServerKeys(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		// Payload mirrors SuggestResources' map literal (id/label/kind/namespace).
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "uid-1", "label": "nginx", "kind": "Pod", "namespace": "default"},
		})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	suggestions, err := api.Suggest("nginx", "default")
	if err != nil {
		t.Fatalf("Suggest error: %v", err)
	}
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(suggestions))
	}
	if suggestions[0].UID != "uid-1" || suggestions[0].Name != "nginx" {
		t.Errorf("unexpected suggestion: %+v", suggestions[0])
	}
	expected := "/api/v1/k8s/resources/graph/suggest?namespace=default&q=nginx"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestSuggestDocumentedKeys(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]Suggestion{
			{UID: "uid-1", Name: "nginx", Kind: "Pod", Namespace: "default"},
		})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	suggestions, err := api.Suggest("nginx", "")
	if err != nil {
		t.Fatalf("Suggest error: %v", err)
	}
	if len(suggestions) != 1 || suggestions[0].Name != "nginx" {
		t.Fatalf("unexpected suggestions: %+v", suggestions)
	}
}

func TestMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Shape mirrors GetKindsAndNamespaces result map (kinds/namespaces).
		json.NewEncoder(w).Encode(map[string]any{
			"kinds":      []string{"Pod", "Service"},
			"namespaces": []string{"default"},
		})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	metadata, err := api.Metadata()
	if err != nil {
		t.Fatalf("Metadata error: %v", err)
	}
	if _, ok := metadata["kinds"]; !ok {
		t.Errorf("expected kinds in metadata: %+v", metadata)
	}
}

func TestResourceDefineURL(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		// Shape mirrors GetResourceDefine result map.
		json.NewEncoder(w).Encode(map[string]any{"resource_define": "{}"})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	define, err := api.ResourceDefine("uid-1")
	if err != nil {
		t.Fatalf("ResourceDefine error: %v", err)
	}
	if _, ok := define["resource_define"]; !ok {
		t.Errorf("expected resource_define key: %+v", define)
	}
	expected := "/api/v1/k8s/resources/graph/resource-define?resourceId=uid-1"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestEdges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GetAllRelationships degrades to an empty array (services/getResource.go:473-477).
		json.NewEncoder(w).Encode([]map[string]any{})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	edges, err := api.Edges()
	if err != nil {
		t.Fatalf("Edges error: %v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(edges), []byte("[]")) {
		t.Errorf("expected bare [], got %s", string(edges))
	}
}

// GetPod 必须按 totalCount 翻页查找：目标在第 2 页（>500 条）时不得误报 not found。
func TestGetPodFindsAcrossPages(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		resp := graphNodesResponse{TotalCount: 600}
		if page == "2" {
			resp.Nodes = []K8sResource{{UID: "uid-600", Name: "target-pod", Kind: "Pod", Namespace: "default"}}
		} else {
			resp.Nodes = make([]K8sResource, 500)
			for i := range resp.Nodes {
				resp.Nodes[i] = K8sResource{UID: "uid-" + strconv.Itoa(i), Name: "pod-" + strconv.Itoa(i), Kind: "Pod"}
			}
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	pod, err := api.GetPod("target-pod", "default")
	if err != nil {
		t.Fatalf("GetPod across pages: %v", err)
	}
	if pod.UID != "uid-600" {
		t.Errorf("expected uid-600, got %s", pod.UID)
	}
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "2" {
		t.Errorf("expected pages [1 2], got %v", pages)
	}
}

// 耗尽所有页仍未命中时返回 not found，且不得无限翻页。
func TestGetPodNotFoundExhaustsPages(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		json.NewEncoder(w).Encode(graphNodesResponse{
			Nodes:      []K8sResource{{UID: "u1", Name: "other", Kind: "Pod"}},
			TotalCount: 600,
		})
	}))
	defer srv.Close()

	api := NewResourcesAPI(client.NewClient(srv.URL, "test-token", "test"))
	_, err := api.GetPod("missing", "default")
	if err == nil {
		t.Fatal("expected not found error")
	}
	if requests != 2 {
		t.Errorf("expected exactly 2 page requests (600/500), got %d", requests)
	}
}

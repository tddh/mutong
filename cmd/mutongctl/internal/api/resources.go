package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

// ResourcesAPI provides typed access to the Mutong K8s Resources API.
type ResourcesAPI struct {
	client *client.Client
}

// NewResourcesAPI creates a new ResourcesAPI.
func NewResourcesAPI(c *client.Client) *ResourcesAPI {
	return &ResourcesAPI{client: c}
}

// K8sResource mirrors a graph node from GET /api/v1/k8s/resources/graph/nodes
// (services/getResource.go:263-273). The server has no status field.
type K8sResource struct {
	UID        string         `json:"id"`
	Name       string         `json:"label"`
	Kind       string         `json:"kind"`
	APIVersion string         `json:"apiVersion"`
	Group      string         `json:"group"`
	Namespace  string         `json:"namespace"`
	Style      map[string]any `json:"style,omitempty"`
}

// graphNodesResponse mirrors the API wrapper for graph/nodes
// (services/getResource.go result map: nodes/edges/totalCount).
type graphNodesResponse struct {
	Nodes      []K8sResource `json:"nodes"`
	Edges      []TopoEdge    `json:"edges"`
	TotalCount int           `json:"totalCount"`
}

// Page selects a result page for graph/nodes (server default pageSize=500,
// max 5000). Zero values omit the parameter and use server defaults.
type Page struct {
	Page     int
	PageSize int
}

func (p Page) params() map[string]string {
	m := map[string]string{}
	if p.Page > 0 {
		m["page"] = strconv.Itoa(p.Page)
	}
	if p.PageSize > 0 {
		m["pageSize"] = strconv.Itoa(p.PageSize)
	}
	return m
}

// listResources performs the HTTP request and unmarshals nodes plus totalCount.
func (a *ResourcesAPI) listResources(path string) ([]K8sResource, int, error) {
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, 0, err
	}
	var resp graphNodesResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, 0, err
	}
	return resp.Nodes, resp.TotalCount, nil
}

func (a *ResourcesAPI) listKind(kind, namespace string, page Page) ([]K8sResource, int, error) {
	params := page.params()
	params["kind"] = NormalizeKind(kind)
	params["namespace"] = namespace
	return a.listResources(BuildPath("/api/v1/k8s/resources/graph/nodes", params))
}

// ListPods retrieves Pod resources, optionally filtered by namespace and page.
func (a *ResourcesAPI) ListPods(namespace string, page Page) ([]K8sResource, int, error) {
	return a.listKind("Pod", namespace, page)
}

// ListNodes retrieves Node resources.
func (a *ResourcesAPI) ListNodes(page Page) ([]K8sResource, int, error) {
	return a.listKind("Node", "", page)
}

// ListDeployments retrieves Deployment resources, optionally filtered by namespace and page.
func (a *ResourcesAPI) ListDeployments(namespace string, page Page) ([]K8sResource, int, error) {
	return a.listKind("Deployment", namespace, page)
}

// ListStatefulSets retrieves StatefulSet resources, optionally filtered by namespace and page.
func (a *ResourcesAPI) ListStatefulSets(namespace string, page Page) ([]K8sResource, int, error) {
	return a.listKind("StatefulSet", namespace, page)
}

// ListDaemonSets retrieves DaemonSet resources, optionally filtered by namespace and page.
func (a *ResourcesAPI) ListDaemonSets(namespace string, page Page) ([]K8sResource, int, error) {
	return a.listKind("DaemonSet", namespace, page)
}

// ListServices retrieves Service resources, optionally filtered by namespace and page.
func (a *ResourcesAPI) ListServices(namespace string, page Page) ([]K8sResource, int, error) {
	return a.listKind("Service", namespace, page)
}

// findByName 按 totalCount 循环翻页查找，避免单页（默认 500）截断导致误报 not found。
func (a *ResourcesAPI) findByName(kind, namespace, name string) (*K8sResource, error) {
	const pageSize = 500
	for page := 1; ; page++ {
		resources, total, err := a.listKind(kind, namespace, Page{Page: page, PageSize: pageSize})
		if err != nil {
			return nil, err
		}
		for i := range resources {
			if resources[i].Name == name {
				return &resources[i], nil
			}
		}
		if len(resources) == 0 || page*pageSize >= total {
			return nil, nil
		}
	}
}

// GetPod retrieves a single Pod by name and namespace.
func (a *ResourcesAPI) GetPod(name, ns string) (*K8sResource, error) {
	res, err := a.findByName("Pod", ns, name)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("pod %s not found in namespace %s", name, ns)
	}
	return res, nil
}

// GetNode retrieves a single Node by name.
func (a *ResourcesAPI) GetNode(name string) (*K8sResource, error) {
	res, err := a.findByName("Node", "", name)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("node %s not found", name)
	}
	return res, nil
}

// TopoGraphNode represents a node in the topology graph.
type TopoGraphNode struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
}

// TopoEdge represents an edge in the topology graph.
type TopoEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Label  string `json:"label"`
}

// TopoGraph represents a topology graph response.
type TopoGraph struct {
	Nodes      []TopoGraphNode `json:"nodes"`
	Edges      []TopoEdge      `json:"edges"`
	TotalCount int             `json:"totalCount"`
}

// TopoGet retrieves topology around a resource by UID and depth.
func (a *ResourcesAPI) TopoGet(uid string, depth int) (*TopoGraph, error) {
	path := BuildPath("/api/v1/k8s/resources/graph/search", map[string]string{
		"resourceId": uid,
		"depth":      strconv.Itoa(depth),
	})
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var graph TopoGraph
	if err := json.Unmarshal(data, &graph); err != nil {
		return nil, err
	}
	return &graph, nil
}

// Suggestion mirrors GET /api/v1/k8s/resources/graph/suggest entries.
// Server code emits keys id/label/kind/namespace (services/getResource.go:383-388);
// the documented shape uses uid/name, so both spellings are accepted on decode.
type Suggestion struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
}

// UnmarshalJSON accepts both server spellings (id/label and uid/name).
func (s *Suggestion) UnmarshalJSON(data []byte) error {
	var raw struct {
		UID       string `json:"uid"`
		ID        string `json:"id"`
		Name      string `json:"name"`
		Label     string `json:"label"`
		Kind      string `json:"kind"`
		Namespace string `json:"namespace"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.UID, s.Name, s.Kind, s.Namespace = raw.UID, raw.Name, raw.Kind, raw.Namespace
	if s.UID == "" {
		s.UID = raw.ID
	}
	if s.Name == "" {
		s.Name = raw.Label
	}
	return nil
}

// Suggest queries the server-side fuzzy search (top 10 matches by name/UID).
// The suggest endpoint has no kind parameter; kind filtering is client-side.
func (a *ResourcesAPI) Suggest(q, namespace string) ([]Suggestion, error) {
	path := BuildPath("/api/v1/k8s/resources/graph/suggest", map[string]string{
		"q":         q,
		"namespace": namespace,
	})
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var suggestions []Suggestion
	if err := json.Unmarshal(data, &suggestions); err != nil {
		return nil, err
	}
	return suggestions, nil
}

// Edges retrieves the full relationship graph (bare JSON from
// GET /api/v1/k8s/resources/graph/edges; the service currently degrades to []).
func (a *ResourcesAPI) Edges() (json.RawMessage, error) {
	return a.getRaw("/api/v1/k8s/resources/graph/edges")
}

// Metadata retrieves graph metadata ({kinds, namespaces}).
func (a *ResourcesAPI) Metadata() (map[string]any, error) {
	data, err := a.getRaw("/api/v1/k8s/resources/graph/metadata")
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// ResourceDefine retrieves the full definition of one resource by UID
// (server returns {resource_define: "<raw JSON string>"}).
func (a *ResourcesAPI) ResourceDefine(resourceID string) (map[string]any, error) {
	path := BuildPath("/api/v1/k8s/resources/graph/resource-define", map[string]string{
		"resourceId": resourceID,
	})
	data, err := a.getRaw(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// LiveList 实时列表（GET /api/v1/k8s/resources/live/list），绕开图快照。
// 返回 {items, totalCount}；kind 必填，namespace/cluster/limit 可选。
func (a *ResourcesAPI) LiveList(kind, namespace, cluster string, limit int) (map[string]any, error) {
	params := map[string]string{"kind": kind}
	if namespace != "" {
		params["namespace"] = namespace
	}
	if cluster != "" {
		params["cluster"] = cluster
	}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	data, err := a.getRaw(BuildPath("/api/v1/k8s/resources/live/list", params))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// LiveGet 实时详情（GET /api/v1/k8s/resources/live/get），返回 resource_define 本体。
// reveal 仅对 Secret 有效，且需服务端 admin+配置开关放行；默认只回 keys。
func (a *ResourcesAPI) LiveGet(kind, name, namespace, cluster string, reveal bool) (map[string]any, error) {
	params := map[string]string{"kind": kind, "name": name}
	if namespace != "" {
		params["namespace"] = namespace
	}
	if cluster != "" {
		params["cluster"] = cluster
	}
	if reveal {
		params["reveal"] = "true"
	}
	data, err := a.getRaw(BuildPath("/api/v1/k8s/resources/live/get", params))
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		ResourceDefine map[string]any `json:"resource_define"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return nil, err
	}
	return wrapper.ResourceDefine, nil
}

func (a *ResourcesAPI) getRaw(path string) (json.RawMessage, error) {
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

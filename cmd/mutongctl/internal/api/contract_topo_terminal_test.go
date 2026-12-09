package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/controllers"
	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/models"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newContractClient(srv *httptest.Server) *client.Client {
	return client.NewClient(srv.URL, "token", "test")
}

// stubK8sSvc implements interfaces.K8sResourceInterface for contract tests.
// Returned payloads mirror the service layer shapes:
//   - GetAllResources: services/getResource.go result map {nodes,edges,totalCount,kinds},
//     node maps as built at services/getResource.go:263-273.
//   - SuggestResources: services/getResource.go:383-388 map literal {id,label,kind,namespace}.
type stubK8sSvc struct {
	gotQuery   map[string]string
	lastReveal bool
	audit      []string
}

func (s *stubK8sSvc) Get(interfaces.RequestContext) (interface{}, error) { return nil, nil }
func (s *stubK8sSvc) Collect(string)                                     {}
func (s *stubK8sSvc) CollectWithContext(context.Context, string)         {}
func (s *stubK8sSvc) Relationship(string)                                {}
func (s *stubK8sSvc) GetAllResources(rc interfaces.RequestContext) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	nodes := []map[string]interface{}{
		{
			"id":         "uid-1",
			"label":      "nginx",
			"kind":       "Pod",
			"apiVersion": "v1",
			"group":      "",
			"namespace":  "default",
			"style":      map[string]interface{}{"fill": "#1890ff"},
		},
	}
	return map[string]interface{}{
		"nodes":      nodes,
		"edges":      []map[string]interface{}{},
		"totalCount": 124,
		"kinds":      []string{"Pod"},
	}, nil
}
func (s *stubK8sSvc) GetAllRelationships(interfaces.RequestContext) (interface{}, error) {
	return []map[string]interface{}{}, nil
}
func (s *stubK8sSvc) GetKindsAndNamespaces(interfaces.RequestContext) (interface{}, error) {
	return map[string]interface{}{
		"kinds":      []string{"Pod", "Service"},
		"namespaces": []string{"default"},
	}, nil
}
func (s *stubK8sSvc) SearchResourceRelationship(rc interfaces.RequestContext) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	return map[string]interface{}{
		"nodes":      []map[string]interface{}{},
		"edges":      []map[string]interface{}{},
		"totalCount": 0,
	}, nil
}
func (s *stubK8sSvc) GetResourceDefine(rc interfaces.RequestContext) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	return map[string]interface{}{"resource_define": "{\"kind\":\"Pod\"}"}, nil
}
func (s *stubK8sSvc) SuggestResources(rc interfaces.RequestContext) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	return []map[string]interface{}{
		{"id": "uid-1", "label": "nginx", "kind": "Pod", "namespace": "default"},
	}, nil
}
func (s *stubK8sSvc) ListLiveResources(rc interfaces.RequestContext) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	return map[string]interface{}{
		"items": []map[string]interface{}{
			{"name": "nats-config", "namespace": rc.QueryDefault("namespace", ""), "kind": rc.Query("kind")},
		},
		"totalCount": 1,
	}, nil
}
func (s *stubK8sSvc) GetLiveResource(rc interfaces.RequestContext, reveal bool) (interface{}, error) {
	s.gotQuery = rc.QueryParams
	s.lastReveal = reveal
	return map[string]interface{}{"resource_define": map[string]interface{}{"kind": rc.Query("kind"), "revealed": reveal}}, nil
}
func (s *stubK8sSvc) SecretRevealAudit(user, kind, ns, name, cluster, clientIP string, allowed bool, reason string) {
	s.audit = append(s.audit, user+"/"+kind+"/"+name+"/"+reason)
}
func (s *stubK8sSvc) ConsumeKafkaMessages()                           {}
func (s *stubK8sSvc) ConsumeKafkaMessagesWithContext(context.Context) {}
func (s *stubK8sSvc) Stop()                                           {}

func newTopoContractServer(register func(*gin.Engine)) *httptest.Server {
	engine := newContractEngine()
	register(engine)
	return httptest.NewServer(engine)
}

// Contract: suggest returns a bare array; nodes wraps nodes/edges/totalCount.
func TestContractK8sSuggestAndNodes(t *testing.T) {
	stub := &stubK8sSvc{}
	srv := newTopoContractServer(func(e *gin.Engine) {
		controllers.NewK8sResourceController(stub).RegisterK8sResourceRoutes(e)
	})
	defer srv.Close()

	api := NewResourcesAPI(newContractClient(srv))

	// Bare array: decoding into a wrapper must fail, into []Suggestion must work.
	suggestions, err := api.Suggest("ngi", "default")
	if err != nil {
		t.Fatalf("Suggest error: %v", err)
	}
	if len(suggestions) != 1 || suggestions[0].UID != "uid-1" || suggestions[0].Name != "nginx" {
		t.Fatalf("unexpected suggestions: %+v", suggestions)
	}
	if stub.gotQuery["q"] != "ngi" || stub.gotQuery["namespace"] != "default" {
		t.Fatalf("suggest params not forwarded: %v", stub.gotQuery)
	}

	// nodes wrapper carries totalCount for truncation hints.
	pods, total, err := api.ListPods("default", Page{Page: 2, PageSize: 20})
	if err != nil {
		t.Fatalf("ListPods error: %v", err)
	}
	if total != 124 {
		t.Fatalf("expected totalCount 124, got %d", total)
	}
	if len(pods) != 1 || pods[0].APIVersion != "v1" || pods[0].Name != "nginx" {
		t.Fatalf("unexpected pods: %+v", pods)
	}
	if stub.gotQuery["page"] != "2" || stub.gotQuery["pageSize"] != "20" || stub.gotQuery["kind"] != "Pod" {
		t.Fatalf("nodes params not forwarded: %v", stub.gotQuery)
	}
}

// stubTraceQuerier implements interfaces.TraceQuerier.
type stubTraceQuerier struct {
	traces   []interfaces.Trace
	spans    []interfaces.Span
	services []string

	gotService, gotOp, gotTraceID string
	gotLimit                      int
}

func (s *stubTraceQuerier) QueryTraces(service, op, traceID string, limit int) ([]interfaces.Trace, error) {
	s.gotService, s.gotOp, s.gotTraceID, s.gotLimit = service, op, traceID, limit
	return s.traces, nil
}
func (s *stubTraceQuerier) GetSpans(traceID string) ([]interfaces.Span, error) {
	s.gotTraceID = traceID
	return s.spans, nil
}
func (s *stubTraceQuerier) GetServices() ([]string, error) { return s.services, nil }

// Contract: all three trace endpoints return bare arrays.
func TestContractTraceBareArrays(t *testing.T) {
	stub := &stubTraceQuerier{
		traces:   []interfaces.Trace{{TraceID: "t1", Duration: 120}},
		spans:    []interfaces.Span{{SpanID: "s1", TraceID: "t1", ServiceName: "svc-a"}},
		services: []string{"svc-a", "svc-b"},
	}
	srv := newTopoContractServer(func(e *gin.Engine) {
		controllers.NewTraceController(stub).RegisterRoutes(e)
	})
	defer srv.Close()

	api := NewTraceAPI(newContractClient(srv))

	traces, err := api.QueryTraces("svc-a", "op", "t1", 5)
	if err != nil {
		t.Fatalf("QueryTraces error: %v", err)
	}
	if len(traces) != 1 || traces[0].TraceID != "t1" {
		t.Fatalf("unexpected traces: %+v", traces)
	}
	if stub.gotService != "svc-a" || stub.gotOp != "op" || stub.gotTraceID != "t1" || stub.gotLimit != 5 {
		t.Fatalf("query params not forwarded: %+v", stub)
	}

	spans, err := api.GetSpans("t1")
	if err != nil {
		t.Fatalf("GetSpans error: %v", err)
	}
	if len(spans) != 1 || spans[0].SpanID != "s1" {
		t.Fatalf("unexpected spans: %+v", spans)
	}

	services, err := api.GetServices()
	if err != nil {
		t.Fatalf("GetServices error: %v", err)
	}
	if len(services) != 2 || services[0] != "svc-a" {
		t.Fatalf("unexpected services: %v", services)
	}
}

// Contract: terminal discovery envelopes. Payloads are constructed from the
// controller response shapes (controllers/terminal_controller.go:157,180,224-229;
// the controller needs a live K8s client, so the envelope is reproduced here):
// {namespaces}, {namespace,pods}, {namespace,pod,containers,initContainers}.
func TestContractTerminalDiscover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/api/v1/terminal/namespaces", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"namespaces": []string{"default", "kube-system"}})
	})
	engine.GET("/api/v1/terminal/pods", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"namespace": c.Query("namespace"), "pods": []string{"nginx-abc"}})
	})
	engine.GET("/api/v1/terminal/containers", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"namespace":      c.Query("namespace"),
			"pod":            c.Query("pod"),
			"containers":     []string{"app"},
			"initContainers": []string{"init"},
		})
	})
	srv := httptest.NewServer(engine)
	defer srv.Close()

	api := NewTerminalAPI(newContractClient(srv))

	namespaces, err := api.Namespaces()
	if err != nil {
		t.Fatalf("Namespaces error: %v", err)
	}
	if len(namespaces) != 2 || namespaces[0] != "default" {
		t.Fatalf("unexpected namespaces: %v", namespaces)
	}

	pods, err := api.Pods("default")
	if err != nil {
		t.Fatalf("Pods error: %v", err)
	}
	if pods.Namespace != "default" || len(pods.Pods) != 1 || pods.Pods[0] != "nginx-abc" {
		t.Fatalf("unexpected pods: %+v", pods)
	}

	containers, err := api.Containers("default", "nginx-abc")
	if err != nil {
		t.Fatalf("Containers error: %v", err)
	}
	if containers.Pod != "nginx-abc" || len(containers.Containers) != 1 || containers.Containers[0] != "app" {
		t.Fatalf("unexpected containers: %+v", containers)
	}
	if len(containers.InitContainers) != 1 || containers.InitContainers[0] != "init" {
		t.Fatalf("unexpected initContainers: %+v", containers)
	}
}

// Contract: business-topology calls wrapper and bare app detail.
// Payloads mirror services.CallEdge (services/business_topology_service.go:35-39)
// and the GetAppDetail bare-object response.
func TestContractBizCallsAndApp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/api/v1/business-topology/calls", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"edges": []map[string]any{
			{"source": "bizapp-c1-default-a", "target": "bizapp-c1-default-b", "relation": "CallsApp"},
		}})
	})
	var gotUID string
	engine.GET("/api/v1/business-topology/app", func(c *gin.Context) {
		gotUID = c.Query("uid")
		c.JSON(http.StatusOK, gin.H{"id": gotUID, "provenance": "trace"})
	})
	srv := httptest.NewServer(engine)
	defer srv.Close()

	api := NewBusinessAPI(newContractClient(srv))

	edges, err := api.GetCalls()
	if err != nil {
		t.Fatalf("GetCalls error: %v", err)
	}
	if len(edges) != 1 || edges[0].Source != "bizapp-c1-default-a" || edges[0].Target != "bizapp-c1-default-b" {
		t.Fatalf("unexpected edges: %+v", edges)
	}

	detail, err := api.GetApp("bizapp-c1-default-a")
	if err != nil {
		t.Fatalf("GetApp error: %v", err)
	}
	if gotUID != "bizapp-c1-default-a" {
		t.Fatalf("uid not forwarded: %q", gotUID)
	}
	if detail["id"] != "bizapp-c1-default-a" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
}

// Contract: GET /api/auth/me returns a bare user object; verify against the
// real AuthController with a sqlite user store.
func TestContractAuthMe(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatal(err)
	}
	// UUID must match the identity middleware's user_uuid ("test").
	user := &models.User{UUID: "test", Username: "tester", Email: "t@example.com", Role: "admin"}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}

	srv := newTopoContractServer(func(e *gin.Engine) {
		ac := controllers.NewAuthController(db, nil, nil)
		e.GET("/api/auth/me", ac.Me)
	})
	defer srv.Close()

	data, err := newContractClient(srv).Do(context.Background(), "GET", "/api/auth/me", nil)
	if err != nil {
		t.Fatalf("me error: %v", err)
	}
	var me map[string]any
	if err := json.Unmarshal(data, &me); err != nil {
		t.Fatalf("me must be a bare object: %v", err)
	}
	if me["username"] != "tester" || me["role"] != "admin" {
		t.Fatalf("unexpected me payload: %+v", me)
	}
	if _, leaked := me["password_hash"]; leaked {
		t.Fatal("password hash leaked in /me")
	}
}

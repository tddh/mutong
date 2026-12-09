package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/controllers"
	"github.com/gin-gonic/gin"
)

func newLiveContractEngine(role string, revealEnabled bool, stub *stubK8sSvc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("role", role)
		c.Set("user_id", uint(1))
		c.Set("user_uuid", "u1")
		c.Next()
	})
	ctrl := controllers.NewK8sResourceController(stub)
	ctrl.AllowSecretReveal = revealEnabled
	ctrl.RegisterK8sResourceRoutes(engine)
	return engine
}

func doLiveGet(t *testing.T, engine *gin.Engine, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	engine.ServeHTTP(rec, req)
	return rec
}

// Contract: live 列表路由不被 graph 通配符吞掉，参数透传到 service。
func TestContractK8sLiveList(t *testing.T) {
	stub := &stubK8sSvc{}
	engine := newLiveContractEngine("admin", false, stub)

	rec := doLiveGet(t, engine, "/api/v1/k8s/resources/live/list?kind=ConfigMap&namespace=runai-backend")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body["totalCount"] != float64(1) {
		t.Fatalf("totalCount = %v", body["totalCount"])
	}
	if stub.gotQuery["kind"] != "ConfigMap" || stub.gotQuery["namespace"] != "runai-backend" {
		t.Fatalf("query not forwarded: %v", stub.gotQuery)
	}
}

// Contract: reveal 三重门控（仅 Secret / admin / 配置开关）+ 审计。
func TestContractK8sLiveRevealGate(t *testing.T) {
	const path = "/api/v1/k8s/resources/live/get?kind=Secret&namespace=runai-backend&name=nats&reveal=true"

	// 非 Secret 的 reveal 请求必须 400（且落审计）
	stub := &stubK8sSvc{}
	engine := newLiveContractEngine("admin", true, stub)
	rec := doLiveGet(t, engine, "/api/v1/k8s/resources/live/get?kind=ConfigMap&namespace=ns&name=cm&reveal=true")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-secret reveal status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(stub.audit) != 1 || !strings.Contains(stub.audit[0], "reveal only applies to Secret") {
		t.Fatalf("audit = %v", stub.audit)
	}

	t.Run("viewer denied", func(t *testing.T) {
		stub := &stubK8sSvc{}
		engine := newLiveContractEngine("viewer", true, stub)
		rec := doLiveGet(t, engine, path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if len(stub.audit) != 1 || !strings.Contains(stub.audit[0], "role not admin") {
			t.Fatalf("audit = %v", stub.audit)
		}
		if stub.lastReveal {
			t.Fatal("service must not be reached with reveal=true")
		}
	})

	t.Run("config switch off denied", func(t *testing.T) {
		stub := &stubK8sSvc{}
		engine := newLiveContractEngine("admin", false, stub)
		rec := doLiveGet(t, engine, path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if len(stub.audit) != 1 || !strings.Contains(stub.audit[0], "allowSecretReveal disabled") {
			t.Fatalf("audit = %v", stub.audit)
		}
	})

	t.Run("admin with switch granted", func(t *testing.T) {
		stub := &stubK8sSvc{}
		engine := newLiveContractEngine("admin", true, stub)
		rec := doLiveGet(t, engine, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if !stub.lastReveal {
			t.Fatal("reveal not forwarded to service")
		}
		if len(stub.audit) != 1 || !strings.Contains(stub.audit[0], "granted") {
			t.Fatalf("audit = %v", stub.audit)
		}
	})

	t.Run("rate limited after 10 per minute", func(t *testing.T) {
		stub := &stubK8sSvc{}
		engine := newLiveContractEngine("admin", true, stub)
		for i := range 10 {
			if rec := doLiveGet(t, engine, path); rec.Code != http.StatusOK {
				t.Fatalf("call %d status = %d", i, rec.Code)
			}
		}
		if rec := doLiveGet(t, engine, path); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("11th call status = %d body=%s", rec.Code, rec.Body.String())
		}
	})
}

// Contract: CLI 封装透传 reveal/limit，并把 resource_define 本体交给输出层。
func TestContractK8sLiveClientAPI(t *testing.T) {
	stub := &stubK8sSvc{}
	srv := httptest.NewServer(newLiveContractEngine("admin", true, stub))
	defer srv.Close()
	a := NewResourcesAPI(newContractClient(srv))

	define, err := a.LiveGet("Secret", "nats", "runai-backend", "", true)
	if err != nil {
		t.Fatalf("LiveGet: %v", err)
	}
	if define["revealed"] != true {
		t.Fatalf("define = %v", define)
	}
	if stub.gotQuery["reveal"] != "true" || stub.gotQuery["name"] != "nats" {
		t.Fatalf("query = %v", stub.gotQuery)
	}

	list, err := a.LiveList("ConfigMap", "runai-backend", "", 50)
	if err != nil {
		t.Fatalf("LiveList: %v", err)
	}
	if list["totalCount"] != float64(1) {
		t.Fatalf("list = %v", list)
	}
	if stub.gotQuery["limit"] != "50" || stub.gotQuery["kind"] != "ConfigMap" {
		t.Fatalf("query = %v", stub.gotQuery)
	}
}

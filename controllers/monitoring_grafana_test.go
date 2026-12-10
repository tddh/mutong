package controllers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// 服务端代拉看板列表契约：未配置 503；配凭据后 Basic Auth 透传上游并返回 JSON 数组；
// 上游非 200（如凭据错 401）转 502 带明确错误，不把 HTML 漏给前端。
func TestGetGrafanaDashboards(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/search" || r.URL.Query().Get("type") != "dash-db" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if gotAuth == "" {
			// 模拟 Grafana 未认证：302 到登录页（HTML），代拉接口必须转 502 而非透传
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write([]byte("<a href=\"/login\">Found</a>"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"uid":"mutong-self","title":"Mutong 自身监控"}]`))
	}))
	t.Cleanup(upstream.Close)

	newEngine := func(url, user, pass string) *gin.Engine {
		e := gin.New()
		NewMonitoringController(zap.NewNop(), nil, url, user, pass).RegisterRoutes(e)
		return e
	}

	t.Run("未配置503", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine("", "", "").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/grafana/dashboards", nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unconfigured = %d, want 503", w.Code)
		}
	})

	t.Run("无凭据上游302转502", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine(upstream.URL, "", "").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/grafana/dashboards", nil))
		if w.Code != http.StatusBadGateway {
			t.Fatalf("anon upstream = %d, want 502", w.Code)
		}
	})

	t.Run("凭据BasicAuth透传并返回数组", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine(upstream.URL, "admin", "s3cret").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/grafana/dashboards", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("authed = %d, want 200", w.Code)
		}
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:s3cret"))
		if gotAuth != want {
			t.Fatalf("upstream auth = %q, want %q", gotAuth, want)
		}
		var boards []map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &boards); err != nil || len(boards) != 1 || boards[0]["uid"] != "mutong-self" {
			t.Fatalf("body = %s (err=%v)", w.Body.String(), err)
		}
	})
}

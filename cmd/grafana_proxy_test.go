package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"gitee.com/tddh/mutong/config"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// 反代契约：未登录 401、已登录透传（剥前缀+注入配置凭据）、裸路径补斜杠、
// 未配置/非法 URL 不注册、上游不可达 502、登录 302 改写、HTML 基址改写+剥 XFO。
func TestGrafanaProxyGuardsAndForwards(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotPath, gotQuery, gotHost, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotHost, gotAuth = r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("grafana-ok"))
	}))
	t.Cleanup(upstream.Close)

	newEngine := func(grafanaURL string, loggedIn bool) *gin.Engine {
		e := gin.New()
		if loggedIn {
			e.Use(func(c *gin.Context) { c.Set("user_id", "u-1"); c.Next() })
		}
		cfg := &config.Config{}
		cfg.Server.GrafanaURL = grafanaURL
		cfg.Server.GrafanaUser = "admin"
		cfg.Server.GrafanaPassword = "s3cret"
		registerGrafanaProxy(e, cfg, zap.NewNop())
		return e
	}

	t.Run("未登录401", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine(upstream.URL, false).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/grafana/d/mutong-self?kiosk", nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("anon = %d, want 401", w.Code)
		}
	})

	t.Run("已登录透传路径与query", func(t *testing.T) {
		// 真实 server 而非 ResponseRecorder：ReverseProxy 对 HTTP/1.1 请求
		// 走 CloseNotifier 路径，Recorder 未实现该接口会 panic。
		srv := httptest.NewServer(newEngine(upstream.URL, true))
		t.Cleanup(srv.Close)
		resp, err := http.Get(srv.URL + "/grafana/d/mutong-self?kiosk&theme=dark")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != "grafana-ok" {
			t.Fatalf("proxied = %d %q, want 200 grafana-ok", resp.StatusCode, body)
		}
		if gotPath != "/d/mutong-self" || gotQuery != "kiosk&theme=dark" {
			t.Fatalf("upstream got %q?%q, want prefix-stripped path + preserved query", gotPath, gotQuery)
		}
		if gotHost == "" {
			t.Fatal("upstream Host empty")
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:s3cret"))
		if gotAuth != wantAuth {
			t.Fatalf("upstream auth = %q, want injected configured credentials", gotAuth)
		}
	})

	t.Run("裸路径补尾斜杠", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine(upstream.URL, true).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/grafana", nil))
		if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/grafana/" {
			t.Fatalf("bare = %d %q, want 301 /grafana/", w.Code, w.Header().Get("Location"))
		}
	})

	t.Run("未配置不注册", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine("", true).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/grafana/api/health", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("unconfigured = %d, want 404", w.Code)
		}
	})

	t.Run("非法URL不注册", func(t *testing.T) {
		w := httptest.NewRecorder()
		newEngine("ftp://bad", true).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/grafana/api/health", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("invalid url = %d, want 404", w.Code)
		}
	})

	t.Run("上游不可达502", func(t *testing.T) {
		dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		deadURL := dead.URL
		dead.Close()
		srv := httptest.NewServer(newEngine(deadURL, true))
		t.Cleanup(srv.Close)
		resp, err := http.Get(srv.URL + "/grafana/api/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("dead upstream = %d, want 502", resp.StatusCode)
		}
	})

	t.Run("上游登录302改写为子路径", func(t *testing.T) {
		loginUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 模拟 Grafana 未登录：302 到根路径 /login（appSubUrl 空）
			http.Redirect(w, r, "/login?redirectTo=%2Fgrafana%2Fd%2Fx", http.StatusFound)
		}))
		t.Cleanup(loginUp.Close)
		srv := httptest.NewServer(newEngine(loginUp.URL, true))
		t.Cleanup(srv.Close)
		client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Get(srv.URL + "/grafana/d/x")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("code = %d, want 302", resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/grafana/login?redirectTo=%2Fgrafana%2Fd%2Fx" {
			t.Fatalf("location = %q, want /grafana/login prefix", loc)
		}
	})

	t.Run("HTML基址与根链接改写", func(t *testing.T) {
		htmlUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "deny")
			_, _ = w.Write([]byte(`<base href="/" /><a href="/login">x</a><script src="/public/build/a.js"></script><a href="//cdn.example/x">y</a><a href="/grafana/d/z">w</a><script>{"appSubUrl":"","appUrl":"http://up/"}</script>`))
		}))
		t.Cleanup(htmlUp.Close)
		srv := httptest.NewServer(newEngine(htmlUp.URL, true))
		t.Cleanup(srv.Close)
		resp, err := http.Get(srv.URL + "/grafana/login")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		want := `<base href="/grafana/" /><a href="/grafana/login">x</a><script src="/grafana/public/build/a.js"></script><a href="//cdn.example/x">y</a><a href="/grafana/d/z">w</a><script>{"appSubUrl":"/grafana","appUrl":"http://up/"}</script>`
		if string(body) != want {
			t.Fatalf("rewritten = %s, want %s", body, want)
		}
		if resp.Header.Get("X-Frame-Options") != "" {
			t.Fatal("X-Frame-Options 应被反代剥离以允许同源内嵌")
		}
	})
}

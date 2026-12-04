package controllers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"

	alertsvc "gitee.com/tddh/mutong/services/alert"
)

// T3：IP 白名单拒绝计 webhook_invalid_total{reason="untrusted_ip"}。
func TestWebhookInvalidMetric_UntrustedIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("MUTONG_WEBHOOK_TRUSTED_IPS", "10.0.0.0/8")
	r := gin.New()
	r.Use(AuthMiddleware(zap.NewNop()))
	r.POST("/api/v1/alerts/webhook", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	before := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("untrusted_ip"))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/webhook", nil)
	req.RemoteAddr = "203.0.113.9:40000"
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("untrusted_ip")) - before; got != 1 {
		t.Fatalf("untrusted_ip 应 +1，got %v", got)
	}
}

// T3：签名拒绝计 bad_signature；重放只计 replay，不得连带计 bad_signature（回归：
// verifier 内 replay/external 分支就地 Abort，中间件兜底分支不再重复计数）。
func TestWebhookInvalidMetric_SignatureAndReplay(t *testing.T) {
	t.Setenv("MUTONG_WEBHOOK_SECRET", "test-secret")
	t.Setenv("MUTONG_WEBHOOK_ALLOW_UNSIGNED", "")
	gin.SetMode(gin.TestMode)

	newRouter := func() *gin.Engine {
		r := gin.New()
		r.Use(WebhookSignatureMiddleware(zap.NewNop()))
		r.POST("/api/v1/alerts/webhook", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		return r
	}
	doReq := func(r *gin.Engine, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/webhook", bytes.NewReader(body))
		req.RemoteAddr = "10.1.2.3:40000"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		r.ServeHTTP(w, req)
		return w
	}

	// 缺签名头 → 401，计 bad_signature
	beforeBad := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature"))
	if w := doReq(newRouter(), []byte(`{}`), nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature")) - beforeBad; got != 1 {
		t.Fatalf("bad_signature 应 +1，got %v", got)
	}

	// 同一中间件实例（同一 verifier 重放缓存）：首次 200，重放 401 只计 replay
	r := newRouter()
	body := []byte(`{"status":"firing"}`)
	headers := signedHeaders("test-secret", body, time.Now().Unix())
	if w := doReq(r, body, headers); w.Code != http.StatusOK {
		t.Fatalf("first delivery expected 200, got %d", w.Code)
	}
	beforeReplay := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("replay"))
	badBeforeReplay := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature"))
	if w := doReq(r, body, headers); w.Code != http.StatusUnauthorized {
		t.Fatalf("replay expected 401, got %d", w.Code)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("replay")) - beforeReplay; got != 1 {
		t.Fatalf("replay 应 +1，got %v", got)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature")) - badBeforeReplay; got != 0 {
		t.Fatalf("replay 拒绝不得连带计 bad_signature，got delta %v", got)
	}
}

// T3：external 鉴权拒绝只计 external_unauthorized，不得连带计 bad_signature。
func TestWebhookInvalidMetric_ExternalNoDoubleCount(t *testing.T) {
	t.Setenv("MUTONG_EXTERNAL_ALERT_TOKEN", "tok")
	t.Setenv("MUTONG_WEBHOOK_TRUSTED_IPS", "")
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebhookSignatureMiddleware(zap.NewNop()))
	r.POST("/api/v1/alerts/external/ceph", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	beforeExt := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("external_unauthorized"))
	beforeBad := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature"))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/external/ceph", nil)
	req.RemoteAddr = "10.1.2.3:40000"
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("external_unauthorized")) - beforeExt; got != 1 {
		t.Fatalf("external_unauthorized 应 +1，got %v", got)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_signature")) - beforeBad; got != 0 {
		t.Fatalf("external 拒绝不得连带计 bad_signature，got delta %v", got)
	}
}

// T3：payload 解析失败计 bad_payload。
func TestWebhookInvalidMetric_BadPayload(t *testing.T) {
	before := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_payload"))
	p := &fakeAlertProcessor{}
	r := newAlertTestRouter(t, p, nil)

	w := doJSON(r, http.MethodPost, "/api/v1/alerts/webhook", `{"alerts":`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	if got := testutil.ToFloat64(alertsvc.WebhookInvalidCounter("bad_payload")) - before; got != 1 {
		t.Fatalf("bad_payload 应 +1，got %v", got)
	}
}

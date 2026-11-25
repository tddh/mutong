package oauth2

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/models"
	oauth2model "gitee.com/tddh/mutong/models/oauth2"
	authsvc "gitee.com/tddh/mutong/services/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// 匿名 POST 不得签发授权码（此前 POST 分支绕过身份检查，可铸造空 subject 授权码）。
func TestAuthorizeAnonymousPostRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterOAuth2Routes(r, nil, testIssuer, nil)

	form := url.Values{
		"client_id":     {"mutong-web"},
		"response_type": {"code"},
		"redirect_uri":  {"/view/callback"},
	}
	w := postForm(r, "/oauth2/authorize", form, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST authorize: got %d, want 401: %s", w.Code, w.Body.String())
	}
}

func newAuthorizeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&oauth2model.OAuth2Client{}, &oauth2model.AuthorizationCode{}, &models.User{}); err != nil {
		t.Fatal(err)
	}
	client := oauth2model.OAuth2Client{
		ClientID: "test-cli", Name: "Test Client",
		RedirectURIs:  `["http://127.0.0.1:9999/callback"]`,
		GrantTypes:    `["authorization_code","refresh_token"]`,
		ResponseTypes: `["code"]`,
		Scopes:        `["read","offline_access"]`,
		Public:        true,
	}
	if err := db.Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

// 端到端验证授权码流程 + refresh 轮换撤销旧 token + /oauth2/revoke 真实生效。
func TestAuthorizeCodeFlowRefreshRotationAndRevocation(t *testing.T) {
	db := newAuthorizeTestDB(t)
	provider := authsvc.NewOAuth2Provider(db, &authsvc.OAuth2Config{
		IssuerURL:            testIssuer,
		AccessTokenLifespan:  15 * time.Minute,
		RefreshTokenLifespan: 168 * time.Hour,
		AuthCodeLifespan:     10 * time.Minute,
		GlobalSecret:         []byte("0123456789012345678901234567890123"),
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_uuid", "uuid-alice") })
	RegisterOAuth2Routes(r, provider, testIssuer, nil)

	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])
	state := strings.Repeat("s", 43)

	authURL := "/oauth2/authorize?" + url.Values{
		"client_id":             {"test-cli"},
		"response_type":         {"code"},
		"redirect_uri":          {"http://127.0.0.1:9999/callback"},
		"scope":                 {"read offline_access"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}.Encode()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, authURL, nil))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("authenticated authorize: got %d, want 303: %s", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("no authorization code in redirect: %s", w.Header().Get("Location"))
	}
	if loc.Query().Get("state") != state {
		t.Fatalf("state mismatch: %q", loc.Query().Get("state"))
	}

	exchange := func(form url.Values) (int, map[string]interface{}) {
		t.Helper()
		w := postForm(r, "/oauth2/token", form, nil)
		var resp map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp
	}

	status, tok := exchange(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"test-cli"},
		"code":          {code},
		"redirect_uri":  {"http://127.0.0.1:9999/callback"},
		"code_verifier": {verifier},
	})
	if status != http.StatusOK {
		t.Fatalf("code exchange: got %d: %v", status, tok)
	}
	rt1, _ := tok["refresh_token"].(string)
	if rt1 == "" {
		t.Fatalf("expected refresh token with offline_access granted: %v", tok)
	}

	status, tok2 := exchange(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"test-cli"},
		"refresh_token": {rt1},
	})
	if status != http.StatusOK {
		t.Fatalf("refresh: got %d: %v", status, tok2)
	}
	rt2, _ := tok2["refresh_token"].(string)
	if rt2 == "" || rt2 == rt1 {
		t.Fatalf("expected rotated refresh token: %v", tok2)
	}

	// 旧 refresh token 重放必须失败（轮换已撤销同家族旧 token）。
	status, replay := exchange(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"test-cli"},
		"refresh_token": {rt1},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("old refresh token replay: got %d, want 400: %v", status, replay)
	}

	// 显式撤销新 refresh token 后同样不可用（此前 /oauth2/revoke 是空操作）。
	if w := postForm(r, "/oauth2/revoke", url.Values{
		"token":           {rt2},
		"token_type_hint": {"refresh_token"},
		"client_id":       {"test-cli"},
	}, nil); w.Code != http.StatusOK {
		t.Fatalf("revoke: got %d: %s", w.Code, w.Body.String())
	}
	status, revoked := exchange(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"test-cli"},
		"refresh_token": {rt2},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("revoked refresh token reuse: got %d, want 400: %v", status, revoked)
	}
}

package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRequestDeviceCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/device/auth" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("client_id") != "mutongctl" {
			t.Fatalf("client_id = %q, want mutongctl", r.Form.Get("client_id"))
		}
		if r.Form.Get("scope") != "read write" {
			t.Fatalf("scope = %q, want read write", r.Form.Get("scope"))
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"device_code":               "dc-1",
			"user_code":                 "ABCD1234",
			"verification_uri":          "https://mutong.example.com/device",
			"verification_uri_complete": "https://mutong.example.com/device?code=ABCD1234",
			"expires_in":                600,
			"interval":                  5,
		})
	}))
	defer server.Close()

	opts := &loginOptions{ServerURL: server.URL, HTTPClient: server.Client()}
	authz, err := requestDeviceCode(opts)
	if err != nil {
		t.Fatal(err)
	}
	if authz.DeviceCode != "dc-1" || authz.UserCode != "ABCD1234" || authz.Interval != 5 {
		t.Fatalf("unexpected device auth response: %+v", authz)
	}
}

func TestRequestDeviceCodeServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid client_id"})
	}))
	defer server.Close()

	opts := &loginOptions{ServerURL: server.URL, HTTPClient: server.Client()}
	if _, err := requestDeviceCode(opts); err == nil || !strings.Contains(err.Error(), "invalid client_id") {
		t.Fatalf("expected invalid client_id error, got %v", err)
	}
}

func TestPollDeviceTokenPendingThenSuccess(t *testing.T) {
	var polls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/token" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("grant_type") != deviceGrantType {
			t.Fatalf("grant_type = %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("device_code") != "dc-1" || r.Form.Get("client_id") != "mutongctl" {
			t.Fatalf("unexpected form: %v", r.Form)
		}
		if atomic.AddInt32(&polls, 1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "mtp_test_token",
			"token_type":   "Bearer",
			"expires_in":   86400,
		})
	}))
	defer server.Close()

	opts := &loginOptions{ServerURL: server.URL, HTTPClient: server.Client()}
	authz := &deviceAuthResponse{DeviceCode: "dc-1", Interval: 1, ExpiresIn: 60}
	token, err := pollDeviceToken(opts, authz)
	if err != nil {
		t.Fatal(err)
	}
	if token.AccessToken != "mtp_test_token" || token.RefreshToken != "" {
		t.Fatalf("unexpected token: %+v", token)
	}
	if atomic.LoadInt32(&polls) != 2 {
		t.Fatalf("expected 2 polls, got %d", polls)
	}
}

func TestPollDeviceTokenDenied(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "access_denied"})
	}))
	defer server.Close()

	opts := &loginOptions{ServerURL: server.URL, HTTPClient: server.Client()}
	authz := &deviceAuthResponse{DeviceCode: "dc-1", Interval: 1, ExpiresIn: 60}
	if _, err := pollDeviceToken(opts, authz); err == nil || !strings.Contains(err.Error(), "授权被拒绝") {
		t.Fatalf("expected denial error, got %v", err)
	}
}

func TestPollDeviceTokenExpired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "expired_device_code"})
	}))
	defer server.Close()

	opts := &loginOptions{ServerURL: server.URL, HTTPClient: server.Client()}
	authz := &deviceAuthResponse{DeviceCode: "dc-1", Interval: 1, ExpiresIn: 60}
	if _, err := pollDeviceToken(opts, authz); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("expected expiry error, got %v", err)
	}
}

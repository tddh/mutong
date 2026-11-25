package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRevokePAT(t *testing.T) {
	var deleted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mtp_abc123xyz" {
			t.Fatalf("missing PAT bearer, got %q", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/tokens":
			_ = json.NewEncoder(w).Encode([]map[string]interface{}{
				{"id": 7, "prefix": "mtp_abc123"},
				{"id": 8, "prefix": "mtp_other9"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/auth/tokens/7":
			deleted = true
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	err := revokeToken(server.URL, tokenEntry{AccessToken: "mtp_abc123xyz"})
	if err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("expected DELETE /api/auth/tokens/7")
	}
}

func TestRevokePATAlreadyInvalid(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	if err := revokeToken(server.URL, tokenEntry{AccessToken: "mtp_expired"}); err != nil {
		t.Fatalf("expired PAT should be treated as already revoked, got %v", err)
	}
}

func TestRevokeRefreshTokenUsesOAuth2Endpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/revoke" {
			t.Fatalf("revoke path = %q, want /oauth2/revoke", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("token") != "rt-1" || r.Form.Get("token_type_hint") != "refresh_token" {
			t.Fatalf("unexpected form: %v", r.Form)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if err := revokeToken(server.URL, tokenEntry{RefreshToken: "rt-1"}); err != nil {
		t.Fatal(err)
	}
}

package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// Payload mirrors controllers/auth_controller.go Me's gin.H literal
// (id/uuid/username/email/display_name/role/auth_provider), bare object.
func TestAuthMeRun(t *testing.T) {
	var reqPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath = r.URL.Path
		json.NewEncoder(w).Encode(map[string]any{
			"id":            1,
			"uuid":          "uuid-test",
			"username":      "tester",
			"email":         "t@example.com",
			"display_name":  "Tester",
			"role":          "admin",
			"auth_provider": "local",
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &MeOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Format: "json"}
	if err := runMe(opts); err != nil {
		t.Fatalf("runMe error: %v", err)
	}
	if reqPath != "/api/auth/me" {
		t.Errorf("unexpected path %q", reqPath)
	}
	out := stdout.String()
	if !strings.Contains(out, "tester") || !strings.Contains(out, "auth_provider") {
		t.Errorf("output should contain user fields, got: %s", out)
	}
}

func TestNewCmdAuthMeRegistered(t *testing.T) {
	f := &Factory{IO: &iostreams.IOStreams{}, Client: client.NewClient("http://localhost", "", "")}
	cmd := NewCmdAuth(f)
	for _, sub := range cmd.Commands() {
		if sub.Name() == "me" {
			return
		}
	}
	t.Error("auth parent missing 'me' subcommand")
}

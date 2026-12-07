package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// Envelope payloads mirror controllers/terminal_controller.go response shapes:
// namespaces (:157), pods (:180), containers (:224-229).
func TestTerminalNamespacesRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"namespaces": []string{"default", "kube-system"}})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &NamespacesOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Format: "json"}
	if err := namespacesRun(opts); err != nil {
		t.Fatalf("namespacesRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "kube-system") {
		t.Errorf("output should contain namespace, got: %s", stdout.String())
	}
}

func TestTerminalPodsRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(map[string]any{"namespace": "default", "pods": []string{"nginx-abc"}})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &PodsOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Namespace: "default", Format: "json"}
	if err := podsRun(opts); err != nil {
		t.Fatalf("podsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "nginx-abc") {
		t.Errorf("output should contain pod name, got: %s", stdout.String())
	}
	if reqURL != "/api/v1/terminal/pods?namespace=default" {
		t.Errorf("unexpected URL %q", reqURL)
	}
}

func TestTerminalContainersRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(map[string]any{
			"namespace":      "default",
			"pod":            "nginx-abc",
			"containers":     []string{"app"},
			"initContainers": []string{"init"},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ContainersOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Namespace: "default", Pod: "nginx-abc", Format: "json"}
	if err := containersRun(opts); err != nil {
		t.Fatalf("containersRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "initContainers") {
		t.Errorf("output should contain initContainers, got: %s", stdout.String())
	}
	if reqURL != "/api/v1/terminal/containers?namespace=default&pod=nginx-abc" {
		t.Errorf("unexpected URL %q", reqURL)
	}
}

func TestTerminalNormalizeShell(t *testing.T) {
	// Server whitelist is /bin/sh, /bin/bash, /bin/ash, /bin/zsh, /bin/dash
	// (controllers/terminal_controller.go:279-283).
	cases := map[string]string{
		"/bin/sh": "/bin/sh",
		"bash":    "/bin/bash",
		"ash":     "/bin/ash",
		"zsh":     "/bin/zsh",
		"dash":    "/bin/dash",
	}
	for in, want := range cases {
		got, ok := normalizeShell(in)
		if !ok || got != want {
			t.Errorf("normalizeShell(%q) = %q,%v; want %q,true", in, got, ok, want)
		}
	}
	if _, ok := normalizeShell("fish"); ok {
		t.Error("fish must be rejected")
	}
}

func TestNewCmdTerminalSubcommands(t *testing.T) {
	f := &Factory{IO: &iostreams.IOStreams{}, Client: client.NewClient("http://localhost", "", "")}
	cmd := NewCmdTerminal(f)
	want := map[string]bool{"namespaces": false, "pods": false, "containers": false}
	for _, sub := range cmd.Commands() {
		if _, ok := want[sub.Name()]; ok {
			want[sub.Name()] = true
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing subcommand %q", name)
		}
	}
	for _, flag := range []string{"cluster", "shell", "namespace", "pod", "container"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("missing --%s flag on terminal", flag)
		}
	}
}

package biz

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/services"
)

// Payloads are real services types marshaled by the server:
// calls wrapper {edges:[services.CallEdge]}, app detail is bare services.BusinessAppDetail.
func TestBizCallsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"edges": []services.CallEdge{{Source: "bizapp-c1-default-a", Target: "bizapp-c1-default-b", Relation: "CallsApp"}},
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &CallsOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Format: "json"}
	if err := callsRun(opts); err != nil {
		t.Fatalf("callsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "bizapp-c1-default-b") {
		t.Errorf("output should contain edge target, got: %s", stdout.String())
	}
}

func TestBizAppRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode(services.BusinessAppDetail{
			UID: "bizapp-c1-default-a", AppName: "a", Namespace: "default", Provenance: "trace",
		})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &AppOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), UID: "bizapp-c1-default-a", Format: "json"}
	if err := appRun(opts); err != nil {
		t.Fatalf("appRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "provenance") {
		t.Errorf("output should contain detail fields, got: %s", stdout.String())
	}
	if reqURL != "/api/v1/business-topology/app?uid=bizapp-c1-default-a" {
		t.Errorf("unexpected URL %q", reqURL)
	}
}

func TestNewCmdBizSubcommands(t *testing.T) {
	f := &Factory{IO: &iostreams.IOStreams{}, Client: client.NewClient("http://localhost", "", "")}
	cmd := NewCmdBiz(f)
	want := map[string]bool{"apps": false, "graph": false, "calls": false, "app": false}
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
}

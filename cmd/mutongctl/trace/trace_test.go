package trace

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/interfaces"
)

// Payloads are real interfaces types marshaled by the server (bare arrays).
func TestTraceQueryRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode([]interfaces.Trace{{TraceID: "t1", Duration: 120}})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &QueryOptions{
		IO: ios, Client: client.NewClient(srv.URL, "token", "test"),
		Service: "svc-a", Operation: "op", TraceID: "t1", Limit: 5, Format: "json",
	}
	if err := queryRun(opts); err != nil {
		t.Fatalf("queryRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "t1") {
		t.Errorf("output should contain trace id, got: %s", stdout.String())
	}
	expected := "/api/v1/trace/query?limit=5&operationName=op&serviceName=svc-a&traceId=t1"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestTraceSpansRun(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		json.NewEncoder(w).Encode([]interfaces.Span{{SpanID: "s1", TraceID: "t1", ServiceName: "svc-a"}})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &SpansOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), TraceID: "t1", Format: "json"}
	if err := spansRun(opts); err != nil {
		t.Fatalf("spansRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "s1") {
		t.Errorf("output should contain span id, got: %s", stdout.String())
	}
	if reqURL != "/api/v1/trace/spans?traceId=t1" {
		t.Errorf("unexpected URL %q", reqURL)
	}
}

func TestTraceServicesRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]string{"svc-a", "svc-b"})
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ServicesOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Format: "json"}
	if err := servicesRun(opts); err != nil {
		t.Fatalf("servicesRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "svc-b") {
		t.Errorf("output should contain service name, got: %s", stdout.String())
	}
}

func TestNewCmdTrace(t *testing.T) {
	f := &Factory{IO: &iostreams.IOStreams{}, Client: client.NewClient("http://localhost", "", "")}
	cmd := NewCmdTrace(f)
	want := map[string]bool{"query": false, "spans": false, "services": false}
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

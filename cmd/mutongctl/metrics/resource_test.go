package metrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/interfaces"
)

func metricPointsJSON(t *testing.T, points []interfaces.MetricDataPoint) []byte {
	t.Helper()
	data, err := json.Marshal(points)
	if err != nil {
		t.Fatalf("marshal metric points: %v", err)
	}
	return data
}

func TestResourceRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(metricPointsJSON(t, []interfaces.MetricDataPoint{
			{MetricName: "pod_cpu_usage_cores", Value: 0.5, Labels: map[string]string{"pod": "test-pod"}, Status: "normal"},
		}))
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ResourceOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Kind:      "Pod",
		Name:      "test-pod",
		Namespace: "default",
		Format:    "json",
	}
	err := resourceRun(opts)
	if err != nil {
		t.Fatalf("resourceRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "pod_cpu_usage_cores") {
		t.Errorf("output should contain 'pod_cpu_usage_cores', got: %s", stdout.String())
	}
}

func TestResourceRunURL(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ResourceOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Kind:      "Pod",
		Name:      "my-pod",
		Namespace: "default",
		Format:    "json",
	}
	err := resourceRun(opts)
	if err != nil {
		t.Fatalf("resourceRun error: %v", err)
	}
	expected := "/api/v1/monitoring/metrics/Pod?name=my-pod&namespace=default"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestResourceRunKindNormalization(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ResourceOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Kind:      "statefulset",
		Name:      "db-0",
		Namespace: "default",
		Format:    "json",
	}
	err := resourceRun(opts)
	if err != nil {
		t.Fatalf("resourceRun error: %v", err)
	}
	expected := "/api/v1/monitoring/metrics/StatefulSet?name=db-0&namespace=default"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestResourceRunNoNamespace(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ResourceOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Kind:   "Node",
		Name:   "node-1",
		Format: "json",
	}
	err := resourceRun(opts)
	if err != nil {
		t.Fatalf("resourceRun error: %v", err)
	}
	expected := "/api/v1/monitoring/metrics/Node?name=node-1"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestTimeseriesRun(t *testing.T) {
	points := []interfaces.TimeSeriesDataPoint{
		{MetricName: "cpu", Values: []interfaces.TimeSeriesValue{{Timestamp: 1700000000, Value: 0.5}}, Labels: map[string]string{}},
	}
	data, err := json.Marshal(points)
	if err != nil {
		t.Fatalf("marshal timeseries: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &TimeseriesOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Expr:   "rate(cpu[5m])",
		Start:  "1700000000",
		End:    "1700003600",
		Step:   "60",
		Format: "json",
	}
	err = timeseriesRun(opts)
	if err != nil {
		t.Fatalf("timeseriesRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "cpu") {
		t.Errorf("output should contain 'cpu', got: %s", stdout.String())
	}
}

func TestTimeseriesRunURL(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &TimeseriesOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Expr:   "rate(cpu[5m])",
		Start:  "1700000000",
		End:    "1700003600",
		Step:   "60",
		Format: "json",
	}
	err := timeseriesRun(opts)
	if err != nil {
		t.Fatalf("timeseriesRun error: %v", err)
	}
	expected := "/api/v1/monitoring/timeseries?end=1700003600&expr=rate%28cpu%5B5m%5D%29&start=1700000000&step=60"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestCatalogRun(t *testing.T) {
	entries := []interfaces.MetricCatalogEntry{
		{Name: "pod_cpu_usage_cores", ResourceType: "Pod", Unit: "cores", Category: "cpu", Thresholds: interfaces.MetricThresholds{Warning: 0.8, Critical: 0.95}},
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal catalog: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &CatalogOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = catalogRun(opts)
	if err != nil {
		t.Fatalf("catalogRun error: %v", err)
	}
	if reqURL != "/api/v1/monitoring/catalog" {
		t.Errorf("unexpected URL %q", reqURL)
	}
	if !strings.Contains(stdout.String(), "pod_cpu_usage_cores") {
		t.Errorf("output should contain 'pod_cpu_usage_cores', got: %s", stdout.String())
	}
}

func TestHealthRun(t *testing.T) {
	data, err := json.Marshal(api.MetricsHealth{Status: "healthy"})
	if err != nil {
		t.Fatalf("marshal health: %v", err)
	}
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &HealthOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = healthRun(opts)
	if err != nil {
		t.Fatalf("healthRun error: %v", err)
	}
	if reqURL != "/api/v1/monitoring/health" {
		t.Errorf("unexpected URL %q", reqURL)
	}
	if !strings.Contains(stdout.String(), "healthy") {
		t.Errorf("output should contain 'healthy', got: %s", stdout.String())
	}
}

func TestNewCmdResource(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdResource(f, nil)
	if cmd.Use != "resource <kind>" {
		t.Errorf("expected Use 'resource <kind>', got '%s'", cmd.Use)
	}
	nameFlag := cmd.Flags().Lookup("name")
	if nameFlag == nil {
		t.Fatal("expected --name flag")
	}
	namespaceFlag := cmd.Flags().Lookup("namespace")
	if namespaceFlag == nil {
		t.Fatal("expected --namespace flag")
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdResourceNamespaceValidation(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}

	// namespaced kind without -n must fail before any request
	cmd := NewCmdResource(f, func(*ResourceOptions) error { return nil })
	cmd.SetArgs([]string{"pod", "--name", "p1"})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--namespace") {
		t.Errorf("expected --namespace required error for pod, got %v", err)
	}

	// Node is cluster-scoped: no -n needed, kind normalized
	var got *ResourceOptions
	cmd = NewCmdResource(f, func(o *ResourceOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"node", "--name", "node-1"})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("node without namespace should pass: %v", err)
	}
	if got.Kind != "Node" {
		t.Errorf("expected normalized kind Node, got %q", got.Kind)
	}
}

func TestNewCmdTimeseries(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdTimeseries(f, nil)
	if cmd.Use != "timeseries" {
		t.Errorf("expected Use 'timeseries', got '%s'", cmd.Use)
	}
	if !strings.Contains(cmd.Short, "admin") {
		t.Errorf("expected admin-only note in Short, got %q", cmd.Short)
	}
	exprFlag := cmd.Flags().Lookup("expr")
	if exprFlag == nil {
		t.Fatal("expected --expr flag")
	}
	startFlag := cmd.Flags().Lookup("start")
	if startFlag == nil {
		t.Fatal("expected --start flag")
	}
	endFlag := cmd.Flags().Lookup("end")
	if endFlag == nil {
		t.Fatal("expected --end flag")
	}
	stepFlag := cmd.Flags().Lookup("step")
	if stepFlag == nil {
		t.Fatal("expected --step flag")
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdMetrics(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdMetrics(f)
	if cmd.Use != "metrics" {
		t.Errorf("expected Use 'metrics', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 4 {
		t.Errorf("expected 4 subcommands, got %d", len(cmd.Commands()))
	}
}

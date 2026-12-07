package alert

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

// testAlert builds a realistic ProcessedAlert payload via the real model type.
func testAlert() alert_models.ProcessedAlert {
	return alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert: alert_models.Alert{
				Fingerprint: "abc123",
				Status:      "firing",
				Labels:      map[string]string{"alertname": "HighCPU", "severity": "warning"},
				Annotations: map[string]string{"summary": "CPU usage high"},
				StartsAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			},
			ResourceUID:   "uid-1",
			ResourceType:  "Pod",
			ResourceName:  "web-1",
			Namespace:     "default",
			NodeName:      "worker-1",
			RelatedAlerts: []string{"def456"},
		},
		Routing: alert_models.RoutingResult{
			Severity: "critical",
			Receiver: "ops",
		},
		ProcessedAt: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC),
		RuleChainID: "default",
	}
}

func marshalAlerts(t *testing.T, alerts []alert_models.ProcessedAlert) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"alerts": alerts, "count": len(alerts)})
	if err != nil {
		t.Fatalf("marshal alerts: %v", err)
	}
	return data
}

func TestListAlertsRun(t *testing.T) {
	payload := marshalAlerts(t, []alert_models.ProcessedAlert{testAlert()})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := listAlertsRun(opts)
	if err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"HighCPU", "resourceUID", "uid-1", "relatedAlerts", "def456"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
}

func TestListAlertsRunTableSeverityFromRouting(t *testing.T) {
	payload := marshalAlerts(t, []alert_models.ProcessedAlert{testAlert()})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "table",
	}
	if err := listAlertsRun(opts); err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "critical") {
		t.Errorf("table severity should come from routing.severity (critical), got: %s", out)
	}
	if strings.Contains(out, "warning") {
		t.Errorf("table should prefer routing.severity over labels severity, got: %s", out)
	}
}

func TestListAlertsRunTableSeverityFallback(t *testing.T) {
	a := testAlert()
	a.Routing.Severity = ""
	payload := marshalAlerts(t, []alert_models.ProcessedAlert{a})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "table",
	}
	if err := listAlertsRun(opts); err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "warning") {
		t.Errorf("table severity should fall back to labels[severity] (warning), got: %s", stdout.String())
	}
}

func TestListAlertsRunWithFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(marshalAlerts(t, nil))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Severity:  "critical",
		Namespace: "default",
		Format:    "json",
	}
	err := listAlertsRun(opts)
	if err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	expected := "/api/v1/alerts?namespace=default&severity=critical"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestListAlertsRunAllFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(marshalAlerts(t, nil))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:           ios,
		Client:       client.NewClient(srv.URL, "token", "test"),
		Severity:     "critical",
		Namespace:    "default",
		ResourceType: "Pod",
		NodeName:     "worker-1",
		Status:       "all",
		ResourceName: "web-1",
		Format:       "json",
	}
	if err := listAlertsRun(opts); err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	expected := "/api/v1/alerts?namespace=default&nodeName=worker-1&resourceName=web-1&resourceType=Pod&severity=critical&status=all"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestListAlertsRunNoFilters(t *testing.T) {
	var reqURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		w.Write(marshalAlerts(t, nil))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	opts := &ListAlertsOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err := listAlertsRun(opts)
	if err != nil {
		t.Fatalf("listAlertsRun error: %v", err)
	}
	expected := "/api/v1/alerts"
	if reqURL != expected {
		t.Errorf("expected URL %q, got %q", expected, reqURL)
	}
}

func TestGetAlertRun(t *testing.T) {
	a := testAlert()
	payload, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal alert: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetAlertOptions{
		IO:          ios,
		Client:      client.NewClient(srv.URL, "token", "test"),
		Fingerprint: "abc123",
		Format:      "json",
	}
	err = getAlertRun(opts)
	if err != nil {
		t.Fatalf("getAlertRun error: %v", err)
	}
	if !strings.Contains(stdout.String(), "abc123") {
		t.Errorf("output should contain 'abc123', got: %s", stdout.String())
	}
}

func TestNewCmdListAlerts(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdListAlerts(f, nil)
	if cmd.Use != "list" {
		t.Errorf("expected Use 'list', got '%s'", cmd.Use)
	}
	for _, name := range []string{"severity", "namespace", "resource-type", "node-name", "status", "resource-name", "output"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestNewCmdGetAlert(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetAlert(f, nil)
	if cmd.Use != "get <fingerprint>" {
		t.Errorf("expected Use 'get <fingerprint>', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdAlert(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdAlert(f)
	if cmd.Use != "alert" {
		t.Errorf("expected Use 'alert', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 5 {
		t.Errorf("expected 5 subcommands, got %d", len(cmd.Commands()))
	}
}

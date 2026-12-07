package system

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

func TestGetSystemStatusRun(t *testing.T) {
	// Payload built from the real DTO mirroring controllers/status_controller.go GetSystemStatus.
	status := api.SystemStatus{
		Diagnosis: api.SystemDiagnosis{
			LLM:       map[string]any{"configured": true, "available": true},
			Diagnosis: map[string]any{"totalDiagnoses": 3, "llmCalls": 2, "ruleOnlyCalls": 1},
		},
		Alerts: api.SystemAlerts{
			Metrics: api.AlertMetrics{
				ReceivedTotal:   10,
				SuppressedTotal: 4,
				NotifiedTotal:   6,
				ActiveFiring:    2,
				ActiveResolved:  1,
			},
			Suppression: map[string]any{"ruleEngineEnabled": true, "activeAlertsCount": 2},
		},
		Infrastructure: api.SystemInfrastructure{
			Nebula: api.NebulaStatus{Available: true},
		},
	}
	payload, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	ios, stdout, _ := iostreams.Test()
	opts := &GetSystemStatusOptions{
		IO:     ios,
		Client: client.NewClient(srv.URL, "token", "test"),
		Format: "json",
	}
	err = getSystemStatusRun(opts)
	if err != nil {
		t.Fatalf("getSystemStatusRun error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"receivedTotal", "suppression", "nebula", "totalDiagnoses"} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q, got: %s", want, out)
		}
	}
}

func TestNewCmdGetSystemStatus(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdGetSystemStatus(f, nil)
	if cmd.Use != "status" {
		t.Errorf("expected Use 'status', got '%s'", cmd.Use)
	}
	outputFlag := cmd.Flags().Lookup("output")
	if outputFlag == nil {
		t.Fatal("expected --output flag")
	}
}

func TestNewCmdSystem(t *testing.T) {
	f := &Factory{
		IO:     &iostreams.IOStreams{},
		Client: client.NewClient("http://localhost", "", ""),
	}
	cmd := NewCmdSystem(f)
	if cmd.Use != "system" {
		t.Errorf("expected Use 'system', got '%s'", cmd.Use)
	}
	if len(cmd.Commands()) != 1 {
		t.Errorf("expected 1 subcommand, got %d", len(cmd.Commands()))
	}
}

package api

import (
	"context"
	"encoding/json"
	"fmt"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

// SystemAPI provides typed access to the Mutong System API.
type SystemAPI struct {
	client *client.Client
}

// NewSystemAPI creates a new SystemAPI.
func NewSystemAPI(c *client.Client) *SystemAPI {
	return &SystemAPI{client: c}
}

// SystemStatus mirrors GET /api/v1/system/status
// (controllers/status_controller.go:68-107).
type SystemStatus struct {
	Diagnosis      SystemDiagnosis      `json:"diagnosis"`
	Alerts         SystemAlerts         `json:"alerts"`
	Infrastructure SystemInfrastructure `json:"infrastructure"`
}

// SystemDiagnosis mirrors the diagnosis section. LLM/Diagnosis inner shapes
// come from diagnosis_svc.Engine.GetLLMStatus/GetDiagnosisStats; kept as maps
// because the engine is optional and the controller emits gin.H literals.
type SystemDiagnosis struct {
	LLM       map[string]any `json:"llm"`
	Diagnosis map[string]any `json:"diagnosis"`
}

// SystemAlerts mirrors the alerts section: metrics + suppression status.
type SystemAlerts struct {
	Metrics     AlertMetrics   `json:"metrics"`
	Suppression map[string]any `json:"suppression"`
}

// AlertMetrics mirrors services/alert.AlertServiceMetrics
// (services/alert/alert_service.go:94-100).
type AlertMetrics struct {
	ReceivedTotal   int64 `json:"receivedTotal"`
	SuppressedTotal int64 `json:"suppressedTotal"`
	NotifiedTotal   int64 `json:"notifiedTotal"`
	ActiveFiring    int64 `json:"activeFiring"`
	ActiveResolved  int64 `json:"activeResolved"`
}

// SystemInfrastructure mirrors the infrastructure section.
type SystemInfrastructure struct {
	Nebula NebulaStatus `json:"nebula"`
}

// NebulaStatus reports graph database availability.
type NebulaStatus struct {
	Available bool `json:"available"`
}

// GetSystemStatus retrieves the system status.
func (a *SystemAPI) GetSystemStatus() (*SystemStatus, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/system/status", nil)
	if err != nil {
		return nil, fmt.Errorf("getting system status: %w", err)
	}
	var status SystemStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

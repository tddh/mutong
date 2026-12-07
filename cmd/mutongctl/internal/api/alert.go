package api

import (
	"context"
	"encoding/json"
	"fmt"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

// AlertAPI provides typed access to the Mutong Alert API.
type AlertAPI struct {
	client *client.Client
}

// NewAlertAPI creates a new AlertAPI.
func NewAlertAPI(c *client.Client) *AlertAPI {
	return &AlertAPI{client: c}
}

// AlertListFilters mirrors the query filters accepted by GET /api/v1/alerts
// (controllers/alert_controller.go GetActiveAlerts). Severity matches
// routing.severity server-side (services/alert/storage.go matchFilters).
type AlertListFilters struct {
	Severity     string
	Namespace    string
	ResourceType string
	NodeName     string
	Status       string
	ResourceName string
}

// listAlertsResponse matches the API response wrapper: {"alerts":[...],"count":N}
type listAlertsResponse struct {
	Alerts []alert_models.ProcessedAlert `json:"alerts"`
	Count  int                           `json:"count"`
}

// ListAlerts retrieves alerts with optional filters.
func (a *AlertAPI) ListAlerts(filters AlertListFilters) ([]alert_models.ProcessedAlert, error) {
	path := BuildPath("/api/v1/alerts", map[string]string{
		"severity":     filters.Severity,
		"namespace":    filters.Namespace,
		"resourceType": filters.ResourceType,
		"nodeName":     filters.NodeName,
		"status":       filters.Status,
		"resourceName": filters.ResourceName,
	})
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("listing alerts: %w", err)
	}
	var resp listAlertsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Alerts, nil
}

// GetAlert retrieves a single alert by fingerprint.
func (a *AlertAPI) GetAlert(fingerprint string) (*alert_models.ProcessedAlert, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/alerts/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("getting alert: %w", err)
	}
	var alert alert_models.ProcessedAlert
	if err := json.Unmarshal(data, &alert); err != nil {
		return nil, err
	}
	return &alert, nil
}

// SuppressorStatus mirrors services/alert.SuppressorStatus
// (services/alert/suppressor.go:29-37).
type SuppressorStatus struct {
	RuleEngineEnabled     bool     `json:"ruleEngineEnabled"`
	RuleChainID           string   `json:"ruleChainId,omitempty"`
	TimeWindowSeconds     int      `json:"timeWindowSeconds"`
	MaxDepth              int      `json:"maxDepth"`
	ActiveAlertsCount     int      `json:"activeAlertsCount"`
	SeverityExceptions    []string `json:"severityExceptions"`
	CriticalityExceptions []string `json:"criticalityExceptions"`
}

// suppressionStatusResponse matches the API wrapper {"ruleEngine": SuppressorStatus}
// (controllers/status_controller.go GetSuppressionStatus).
type suppressionStatusResponse struct {
	RuleEngine SuppressorStatus `json:"ruleEngine"`
}

// GetSuppressionStatus retrieves the current suppression status.
func (a *AlertAPI) GetSuppressionStatus() (*SuppressorStatus, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/alerts/suppression/status", nil)
	if err != nil {
		return nil, fmt.Errorf("getting suppression status: %w", err)
	}
	var resp suppressionStatusResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return &resp.RuleEngine, nil
}

// AlertSourceInfo mirrors the SourceInfo returned by GET /api/v1/alerts/sources
// (controllers/alert_controller.go ListAlertSources).
type AlertSourceInfo struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	DisplayName string `json:"displayName"`
	Strategy    string `json:"strategy"`
}

// listSourcesResponse matches the API response wrapper: {"sources":[...],"count":N}
type listSourcesResponse struct {
	Sources []AlertSourceInfo `json:"sources"`
	Count   int               `json:"count"`
}

// ListSources retrieves registered external alert sources.
func (a *AlertAPI) ListSources() ([]AlertSourceInfo, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/alerts/sources", nil)
	if err != nil {
		return nil, fmt.Errorf("listing alert sources: %w", err)
	}
	var resp listSourcesResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Sources, nil
}

// AlertHealth matches GET /api/v1/alerts/health: {"status":"healthy"}.
type AlertHealth struct {
	Status string `json:"status"`
}

// Health checks the alert subsystem health.
func (a *AlertAPI) Health() (*AlertHealth, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/alerts/health", nil)
	if err != nil {
		return nil, fmt.Errorf("getting alert health: %w", err)
	}
	var health AlertHealth
	if err := json.Unmarshal(data, &health); err != nil {
		return nil, err
	}
	return &health, nil
}

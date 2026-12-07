package api

import (
	"context"
	"encoding/json"
	"fmt"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

// StatsAPI provides typed access to the Mutong Stats API.
type StatsAPI struct {
	client *client.Client
}

// NewStatsAPI creates a new StatsAPI.
func NewStatsAPI(c *client.Client) *StatsAPI {
	return &StatsAPI{client: c}
}

// Overview mirrors GET /api/v1/stats/overview
// (controllers/stats_controller.go:47-63).
type Overview struct {
	Resources  map[string]int           `json:"resources"`
	Alerts     OverviewAlertCounts      `json:"alerts"`
	Inspection OverviewInspectionCounts `json:"inspection"`
}

// OverviewAlertCounts mirrors the alerts section of the overview response.
type OverviewAlertCounts struct {
	Active     int64 `json:"active"`
	Suppressed int64 `json:"suppressed"`
}

// OverviewInspectionCounts mirrors the inspection section of the overview response.
type OverviewInspectionCounts struct {
	Issues int64 `json:"issues"`
}

// SyncResult is the {"status":...} envelope returned by POST /api/v1/stats/sync
// and POST /api/v1/stats/backfill-relationships
// (controllers/stats_controller.go:111-131).
type SyncResult struct {
	Status string `json:"status"`
}

// ResourceTotal mirrors GET /api/v1/stats/resource-total: {"total":N}
// (controllers/stats_controller.go GetResourceTotal).
type ResourceTotal struct {
	Total int `json:"total"`
}

// GetOverview retrieves the resource overview statistics.
func (a *StatsAPI) GetOverview() (*Overview, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/stats/overview", nil)
	if err != nil {
		return nil, fmt.Errorf("getting stats overview: %w", err)
	}
	var overview Overview
	if err := json.Unmarshal(data, &overview); err != nil {
		return nil, err
	}
	return &overview, nil
}

// SyncStats triggers a manual sync of resource statistics (background task).
func (a *StatsAPI) SyncStats() (*SyncResult, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/stats/sync", nil)
	if err != nil {
		return nil, fmt.Errorf("syncing stats: %w", err)
	}
	var result SyncResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetResourceTotal retrieves the total count of non-deleted K8s resources.
func (a *StatsAPI) GetResourceTotal() (*ResourceTotal, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/stats/resource-total", nil)
	if err != nil {
		return nil, fmt.Errorf("getting resource total: %w", err)
	}
	var total ResourceTotal
	if err := json.Unmarshal(data, &total); err != nil {
		return nil, err
	}
	return &total, nil
}

// Backfill triggers a relationship backfill (background task).
func (a *StatsAPI) Backfill() (*SyncResult, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/stats/backfill-relationships", nil)
	if err != nil {
		return nil, fmt.Errorf("backfilling relationships: %w", err)
	}
	var result SyncResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

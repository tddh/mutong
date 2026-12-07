package api

import (
	"context"
	"encoding/json"
	"fmt"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/interfaces"
)

// MetricsAPI provides typed access to the Mutong Metrics API.
type MetricsAPI struct {
	client *client.Client
}

// NewMetricsAPI creates a new MetricsAPI.
func NewMetricsAPI(c *client.Client) *MetricsAPI {
	return &MetricsAPI{client: c}
}

// MetricDataPoint is the server-side metric point (interfaces/metrics_querier.go).
type MetricDataPoint = interfaces.MetricDataPoint

// TimeseriesDataPoint is the server-side timeseries result (interfaces.TimeSeriesDataPoint).
type TimeseriesDataPoint = interfaces.TimeSeriesDataPoint

// TimeseriesValue is a single timeseries sample (interfaces.TimeSeriesValue).
type TimeseriesValue = interfaces.TimeSeriesValue

// MetricCatalogEntry is a catalog entry (interfaces.MetricCatalogEntry).
type MetricCatalogEntry = interfaces.MetricCatalogEntry

// MetricsHealth mirrors the {status} envelope of GET /api/v1/monitoring/health
// (controllers/monitoring_controller.go GetSystemHealth).
type MetricsHealth struct {
	Status string `json:"status"`
}

// GetResourceMetrics retrieves metrics for a specific resource by kind, name, and namespace.
// kind is normalized (pod→Pod etc.); the server matches Pod/Node/Deployment/StatefulSet/DaemonSet/Service.
// Node is cluster-scoped and needs no namespace; other kinds require one.
func (a *MetricsAPI) GetResourceMetrics(kind, name, namespace string) ([]MetricDataPoint, error) {
	path := BuildPath("/api/v1/monitoring/metrics/"+NormalizeKind(kind), map[string]string{
		"name":      name,
		"namespace": namespace,
	})

	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("getting resource metrics: %w", err)
	}
	var results []MetricDataPoint
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, err
	}
	return results, nil
}

// GetTimeseries queries metric timeseries data with a PromQL expression.
// Admin-only on the server (RequireRole("admin")); expr is URL-escaped via BuildPath.
func (a *MetricsAPI) GetTimeseries(expr, start, end, step string) ([]TimeseriesDataPoint, error) {
	path := BuildPath("/api/v1/monitoring/timeseries", map[string]string{
		"expr":  expr,
		"start": start,
		"end":   end,
		"step":  step,
	})

	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("querying timeseries: %w", err)
	}
	var results []TimeseriesDataPoint
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, err
	}
	return results, nil
}

// GetCatalog retrieves the metric catalog (bare []interfaces.MetricCatalogEntry).
func (a *MetricsAPI) GetCatalog() ([]MetricCatalogEntry, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/monitoring/catalog", nil)
	if err != nil {
		return nil, fmt.Errorf("getting metric catalog: %w", err)
	}
	var entries []MetricCatalogEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// GetHealth checks the monitoring backend health ({status:"healthy"}).
func (a *MetricsAPI) GetHealth() (MetricsHealth, error) {
	var health MetricsHealth
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/monitoring/health", nil)
	if err != nil {
		return health, fmt.Errorf("getting monitoring health: %w", err)
	}
	if err := json.Unmarshal(data, &health); err != nil {
		return health, err
	}
	return health, nil
}

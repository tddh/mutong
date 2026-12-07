package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

// ClusterAPI provides typed access to the Mutong Cluster API.
type ClusterAPI struct {
	client *client.Client
}

// NewClusterAPI creates a new ClusterAPI.
func NewClusterAPI(c *client.Client) *ClusterAPI {
	return &ClusterAPI{client: c}
}

// Cluster mirrors ClusterInfo from GET /api/v1/clusters
// (controllers/cluster_controller.go:45-53).
type Cluster struct {
	Name            string    `json:"name"`
	Region          string    `json:"region"`
	Context         string    `json:"context"`
	Endpoint        string    `json:"endpoint"`
	Status          string    `json:"status"`
	Enable          bool      `json:"enable"`
	LastHealthCheck time.Time `json:"last_health_check"`
}

// ClusterHealth mirrors GET /api/v1/clusters/:name/health
// (controllers/cluster_controller.go CheckHealth; error only on unhealthy).
type ClusterHealth struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// ClusterStats mirrors GET /api/v1/clusters/:name/stats:
// {"cluster":name,"stats":{pods,nodes,services,deployments}}
// (controllers/cluster_controller.go GetStats).
type ClusterStats struct {
	Cluster string         `json:"cluster"`
	Stats   map[string]int `json:"stats"`
}

// clusterListResponse matches API: {"clusters":[...],"count":N}
type clusterListResponse struct {
	Clusters []Cluster `json:"clusters"`
	Count    int       `json:"count"`
}

// ListClusters retrieves all clusters.
func (a *ClusterAPI) ListClusters() ([]Cluster, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/clusters", nil)
	if err != nil {
		return nil, fmt.Errorf("listing clusters: %w", err)
	}
	var resp clusterListResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Clusters, nil
}

// GetClusterHealth retrieves health information for a specific cluster.
func (a *ClusterAPI) GetClusterHealth(name string) (*ClusterHealth, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/clusters/"+name+"/health", nil)
	if err != nil {
		return nil, fmt.Errorf("getting cluster health: %w", err)
	}
	var health ClusterHealth
	if err := json.Unmarshal(data, &health); err != nil {
		return nil, err
	}
	return &health, nil
}

// GetClusterStats retrieves statistics for a specific cluster.
func (a *ClusterAPI) GetClusterStats(name string) (*ClusterStats, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/clusters/"+name+"/stats", nil)
	if err != nil {
		return nil, fmt.Errorf("getting cluster stats: %w", err)
	}
	var stats ClusterStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return nil, err
	}
	return &stats, nil
}

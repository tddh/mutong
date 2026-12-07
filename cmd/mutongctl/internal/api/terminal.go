package api

import (
	"context"
	"encoding/json"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
)

// TerminalAPI provides typed access to the terminal discovery endpoints
// (controllers/terminal_controller.go namespaces/pods/containers).
type TerminalAPI struct {
	client *client.Client
}

// NewTerminalAPI creates a new TerminalAPI.
func NewTerminalAPI(c *client.Client) *TerminalAPI {
	return &TerminalAPI{client: c}
}

// TerminalPods mirrors GET /api/v1/terminal/pods ({namespace, pods}).
type TerminalPods struct {
	Namespace string   `json:"namespace"`
	Pods      []string `json:"pods"`
}

// TerminalContainers mirrors GET /api/v1/terminal/containers
// ({namespace, pod, containers, initContainers}).
type TerminalContainers struct {
	Namespace      string   `json:"namespace"`
	Pod            string   `json:"pod"`
	Containers     []string `json:"containers"`
	InitContainers []string `json:"initContainers"`
}

// Namespaces lists namespaces available for terminal access.
func (a *TerminalAPI) Namespaces() ([]string, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/terminal/namespaces", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Namespaces []string `json:"namespaces"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Namespaces, nil
}

// Pods lists pod names in a namespace.
func (a *TerminalAPI) Pods(namespace string) (*TerminalPods, error) {
	data, err := a.client.Do(context.Background(), "GET",
		BuildPath("/api/v1/terminal/pods", map[string]string{"namespace": namespace}), nil)
	if err != nil {
		return nil, err
	}
	var resp TerminalPods
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Containers lists container names of a pod.
func (a *TerminalAPI) Containers(namespace, pod string) (*TerminalContainers, error) {
	data, err := a.client.Do(context.Background(), "GET",
		BuildPath("/api/v1/terminal/containers", map[string]string{"namespace": namespace, "pod": pod}), nil)
	if err != nil {
		return nil, err
	}
	var resp TerminalContainers
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

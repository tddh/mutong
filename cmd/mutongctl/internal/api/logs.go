package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/interfaces"
)

// LogsAPI provides typed access to the Mutong Logs API.
type LogsAPI struct {
	client *client.Client
}

// NewLogsAPI creates a new LogsAPI.
func NewLogsAPI(c *client.Client) *LogsAPI {
	return &LogsAPI{client: c}
}

// LogEntry is the server-side log entry (interfaces/log_querier.go).
type LogEntry = interfaces.LogEntry

// GetPodLogs retrieves pod logs. namespace and name are required by the server
// (controllers/log_controller.go getPodLogs); since is a user time window
// ("15m"/"1h"/"2d"/minutes) converted to integer minutes.
func (a *LogsAPI) GetPodLogs(name, namespace, container, since string, tail int) ([]LogEntry, error) {
	sinceMin, err := SinceParam(since)
	if err != nil {
		return nil, err
	}
	params := map[string]string{
		"name":      name,
		"namespace": namespace,
		"container": container,
		"since":     sinceMin,
	}
	if tail > 0 {
		params["tail"] = strconv.Itoa(tail)
	}
	return a.fetchLogs(BuildPath("/api/v1/logs/pod", params))
}

// SearchLogs searches logs by keyword. The server parameter is query (not q),
// see controllers/log_controller.go searchLogs.
func (a *LogsAPI) SearchLogs(query, namespace, since string, max int) ([]LogEntry, error) {
	sinceMin, err := SinceParam(since)
	if err != nil {
		return nil, err
	}
	params := map[string]string{
		"query":     query,
		"namespace": namespace,
		"since":     sinceMin,
	}
	if max > 0 {
		params["max"] = strconv.Itoa(max)
	}
	return a.fetchLogs(BuildPath("/api/v1/logs/search", params))
}

// GetErrorLogs retrieves error-level logs, optionally filtered by namespace and time range.
func (a *LogsAPI) GetErrorLogs(namespace, since string) ([]LogEntry, error) {
	return a.fetchLevelLogs("errors", namespace, since)
}

// GetWarnLogs retrieves warning-level logs, optionally filtered by namespace and time range.
func (a *LogsAPI) GetWarnLogs(namespace, since string) ([]LogEntry, error) {
	return a.fetchLevelLogs("warn", namespace, since)
}

// GetInfoLogs retrieves info-level logs, optionally filtered by namespace and time range.
func (a *LogsAPI) GetInfoLogs(namespace, since string) ([]LogEntry, error) {
	return a.fetchLevelLogs("info", namespace, since)
}

func (a *LogsAPI) fetchLevelLogs(level, namespace, since string) ([]LogEntry, error) {
	sinceMin, err := SinceParam(since)
	if err != nil {
		return nil, err
	}
	return a.fetchLogs(BuildPath("/api/v1/logs/"+level, map[string]string{
		"namespace": namespace,
		"since":     sinceMin,
	}))
}

func (a *LogsAPI) fetchLogs(path string) ([]LogEntry, error) {
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching logs: %w", err)
	}
	var entries []LogEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

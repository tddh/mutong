package api

import (
	"context"
	"encoding/json"
	"fmt"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/models/executor"
)

// ExecutorAPI provides typed access to the Mutong Executor API.
type ExecutorAPI struct {
	client *client.Client
}

// NewExecutorAPI creates a new ExecutorAPI.
func NewExecutorAPI(c *client.Client) *ExecutorAPI {
	return &ExecutorAPI{client: c}
}

// ExecutorStatus represents the executor status
// (controllers/executor_controller.go status).
type ExecutorStatus struct {
	Enabled       bool   `json:"enabled"`
	AutoMode      bool   `json:"autoMode"`
	AuditLogCount int    `json:"auditLogCount"`
	AuditLogType  string `json:"auditLogType"`
}

// AutoModeResult mirrors the {autoMode} envelope of POST /api/v1/executor/toggle
// (controllers/executor_controller.go toggleAutoMode).
type AutoModeResult struct {
	AutoMode bool `json:"autoMode"`
}

// DiagnoseAndExecuteResult mirrors the {diagnosis, execution} envelope of
// POST /api/v1/executor/diagnose-and-execute; execution is null unless autoMode
// triggered an immediate execution (controllers/executor_controller.go diagnoseAndExecute).
type DiagnoseAndExecuteResult struct {
	Diagnosis *diagnosis.DiagnosisResult `json:"diagnosis"`
	Execution *executor.ExecutionResult  `json:"execution"`
}

// Execute submits an execution plan to the executor.
func (a *ExecutorAPI) Execute(plan executor.ExecutionPlan) (*executor.ExecutionResult, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/executor/execute", plan)
	if err != nil {
		return nil, fmt.Errorf("executing plan: %w", err)
	}
	var result executor.ExecutionResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Approve approves a pending audit plan; the plan executes immediately.
// 409 responses carry the server's conflict message verbatim (already executed /
// cancelled / already approved) via the client's unified error format.
func (a *ExecutorAPI) Approve(id string) (*executor.ExecutionResult, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/executor/audit/"+id+"/approve", nil)
	if err != nil {
		return nil, fmt.Errorf("approving audit plan: %w", err)
	}
	var result executor.ExecutionResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Toggle switches the executor's auto mode on or off.
func (a *ExecutorAPI) Toggle(autoMode bool) (*AutoModeResult, error) {
	body := map[string]bool{"autoMode": autoMode}
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/executor/toggle", body)
	if err != nil {
		return nil, fmt.Errorf("toggling auto mode: %w", err)
	}
	var result AutoModeResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DiagnoseAndExecute runs a diagnosis and, when autoMode is enabled, executes
// the derived remediation plan immediately.
func (a *ExecutorAPI) DiagnoseAndExecute(req diagnosis.DiagnosisRequest) (*DiagnoseAndExecuteResult, error) {
	data, err := a.client.DoLongRunning(context.Background(), "POST", "/api/v1/executor/diagnose-and-execute", req)
	if err != nil {
		return nil, fmt.Errorf("diagnose and execute: %w", err)
	}
	var result DiagnoseAndExecuteResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetAuditLogs retrieves audit logs, optionally filtered.
func (a *ExecutorAPI) GetAuditLogs(action, namespace, autoExecuted, fingerprint string) ([]executor.AuditLog, error) {
	path := BuildPath("/api/v1/executor/audit", map[string]string{
		"action":       action,
		"namespace":    namespace,
		"autoExecuted": autoExecuted,
		"fingerprint":  fingerprint,
	})
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("getting audit logs: %w", err)
	}
	var logs []executor.AuditLog
	if err := json.Unmarshal(data, &logs); err != nil {
		return nil, err
	}
	return logs, nil
}

// GetStatus retrieves the executor status.
func (a *ExecutorAPI) GetStatus() (*ExecutorStatus, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/executor/status", nil)
	if err != nil {
		return nil, fmt.Errorf("getting executor status: %w", err)
	}
	var status ExecutorStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

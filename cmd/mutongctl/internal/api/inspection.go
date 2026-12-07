package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/models/inspection"
)

// InspectionAPI provides typed access to the Mutong Inspection API.
type InspectionAPI struct {
	client *client.Client
}

// NewInspectionAPI creates a new InspectionAPI.
func NewInspectionAPI(c *client.Client) *InspectionAPI {
	return &InspectionAPI{client: c}
}

// InspectionExecuteResult wraps POST /inspection/execute: {status,total,results}.
type InspectionExecuteResult struct {
	Status  string                        `json:"status"`
	Total   int                           `json:"total"`
	Results []inspection.InspectionResult `json:"results"`
}

// InspectionReportsResult wraps GET /inspection/reports: {reports,count}.
type InspectionReportsResult struct {
	Reports []inspection.InspectionReport `json:"reports"`
	Count   int                           `json:"count"`
}

// RunInspection triggers a manual inspection execution (long-running).
func (a *InspectionAPI) RunInspection() (*InspectionExecuteResult, error) {
	data, err := a.client.DoLongRunning(context.Background(), "POST", "/api/v1/inspection/execute", nil)
	if err != nil {
		return nil, fmt.Errorf("running inspection: %w", err)
	}
	var result InspectionExecuteResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetLatestReport retrieves the most recent inspection report.
func (a *InspectionAPI) GetLatestReport() (*inspection.InspectionReport, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/inspection/report", nil)
	if err != nil {
		return nil, fmt.Errorf("getting latest report: %w", err)
	}
	var report inspection.InspectionReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// ListReports retrieves historical inspection reports. start/end are required
// by the server (RFC3339); limit/offset <= 0 fall back to server defaults.
func (a *InspectionAPI) ListReports(start, end string, limit, offset int) (*InspectionReportsResult, error) {
	if start == "" || end == "" {
		return nil, fmt.Errorf("[ERROR] start and end are required (RFC3339)\n[HINT] use --start/--end, or omit both to default to the last 7 days")
	}
	params := map[string]string{"start": start, "end": end}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	if offset > 0 {
		params["offset"] = strconv.Itoa(offset)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/inspection/reports", params), nil)
	if err != nil {
		return nil, fmt.Errorf("listing reports: %w", err)
	}
	var result InspectionReportsResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetReport retrieves a specific inspection report by ID.
func (a *InspectionAPI) GetReport(id string) (*inspection.InspectionReport, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/inspection/reports/"+id, nil)
	if err != nil {
		return nil, fmt.Errorf("getting report: %w", err)
	}
	var report inspection.InspectionReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// CompareReports compares two inspection reports by their IDs.
func (a *InspectionAPI) CompareReports(id1, id2 string) (*inspection.ComparisonResult, error) {
	path := fmt.Sprintf("/api/v1/inspection/reports/%s/compare/%s", id1, id2)
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("comparing reports: %w", err)
	}
	var result inspection.ComparisonResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetTrend retrieves inspection trend data for the specified number of days.
func (a *InspectionAPI) GetTrend(days int) ([]inspection.TrendPoint, error) {
	params := map[string]string{}
	if days > 0 {
		params["days"] = strconv.Itoa(days)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/inspection/trend", params), nil)
	if err != nil {
		return nil, fmt.Errorf("getting trend: %w", err)
	}
	var resp struct {
		Days  int                     `json:"days"`
		Trend []inspection.TrendPoint `json:"trend"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Trend, nil
}

// RulesAPI provides typed access to inspection rule management.
// command 类型规则（checkType 或 checkConfig.type 为 command）服务端强制 admin 门禁。
type RulesAPI struct {
	client *client.Client
}

// NewRulesAPI creates a new RulesAPI.
func NewRulesAPI(c *client.Client) *RulesAPI {
	return &RulesAPI{client: c}
}

// RuleStatusResult wraps DELETE /rules/:id: {status:"deleted"}.
type RuleStatusResult struct {
	Status string `json:"status"`
}

// RuleToggleResult wraps POST /rules/:id/toggle: {status:"toggled",enabled}.
type RuleToggleResult struct {
	Status  string `json:"status"`
	Enabled bool   `json:"enabled"`
}

// List returns all inspection rules (bare array).
func (a *RulesAPI) List() ([]inspection.InspectionRuleModel, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/inspection/rules", nil)
	if err != nil {
		return nil, fmt.Errorf("listing rules: %w", err)
	}
	var rules []inspection.InspectionRuleModel
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

// Create creates a new inspection rule (command-type rules require admin).
func (a *RulesAPI) Create(rule inspection.InspectionRuleModel) (*inspection.InspectionRuleModel, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/inspection/rules", rule)
	if err != nil {
		return nil, fmt.Errorf("creating rule: %w", err)
	}
	var created inspection.InspectionRuleModel
	if err := json.Unmarshal(data, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// Update replaces an inspection rule by ID (command-type rules require admin).
func (a *RulesAPI) Update(id uint, rule inspection.InspectionRuleModel) (*inspection.InspectionRuleModel, error) {
	data, err := a.client.Do(context.Background(), "PUT", "/api/v1/inspection/rules/"+strconv.FormatUint(uint64(id), 10), rule)
	if err != nil {
		return nil, fmt.Errorf("updating rule: %w", err)
	}
	var updated inspection.InspectionRuleModel
	if err := json.Unmarshal(data, &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

// Delete removes an inspection rule by ID.
func (a *RulesAPI) Delete(id uint) (*RuleStatusResult, error) {
	data, err := a.client.Do(context.Background(), "DELETE", "/api/v1/inspection/rules/"+strconv.FormatUint(uint64(id), 10), nil)
	if err != nil {
		return nil, fmt.Errorf("deleting rule: %w", err)
	}
	var result RuleStatusResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Toggle enables or disables an inspection rule.
func (a *RulesAPI) Toggle(id uint, enabled bool) (*RuleToggleResult, error) {
	body := map[string]bool{"enabled": enabled}
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/inspection/rules/"+strconv.FormatUint(uint64(id), 10)+"/toggle", body)
	if err != nil {
		return nil, fmt.Errorf("toggling rule: %w", err)
	}
	var result RuleToggleResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/models/retrospective"
)

// RetrospectiveAPI provides typed access to the Mutong Retrospective API.
type RetrospectiveAPI struct {
	client *client.Client
}

// NewRetrospectiveAPI creates a new RetrospectiveAPI.
func NewRetrospectiveAPI(c *client.Client) *RetrospectiveAPI {
	return &RetrospectiveAPI{client: c}
}

// PostmortemListItem mirrors services/retrospective/retrospective_service.go:1456-1469
// (PostmortemListItem), the list item returned by GET /retrospective/list.
type PostmortemListItem struct {
	Fingerprint      string    `json:"fingerprint"`
	IncidentTitle    string    `json:"incident_title"`
	Severity         string    `json:"severity"`
	StartTime        time.Time `json:"start_time"`
	EndTime          time.Time `json:"end_time"`
	Duration         string    `json:"duration"`
	ResourceKind     string    `json:"resource_kind"`
	ResourceName     string    `json:"resource_name"`
	Namespace        string    `json:"namespace"`
	RootCauseSummary string    `json:"root_cause_summary"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RetrospectiveListResult mirrors services/retrospective/retrospective_service.go:1482-1487
// (ListResult), the paginated response of GET /retrospective/list.
type RetrospectiveListResult struct {
	Items    []PostmortemListItem `json:"items"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}

// RetrospectiveListFilter carries the query parameters of GET /retrospective/list.
// 参数名与服务端 controllers/retrospective_controller.go listPostmortems 一致。
type RetrospectiveListFilter struct {
	Severity     string
	Page         int
	PageSize     int
	Namespace    string
	ResourceKind string
	ResourceName string
	Keyword      string
	StartTime    string
	EndTime      string
	FaultType    string
}

// UpdatePostmortemRequest mirrors services/retrospective/retrospective_service.go:677-683
// (UpdatePostmortemRequest)。RootCause/Resolution 为指针：nil 表示不修改该字段。
type UpdatePostmortemRequest struct {
	RootCause      *string                    `json:"root_cause"`
	Resolution     *string                    `json:"resolution"`
	LessonsLearned []string                   `json:"lessons_learned"`
	ActionItems    []retrospective.ActionItem `json:"action_items"`
	UpdatedBy      string                     `json:"updated_by"`
	Reason         string                     `json:"reason,omitempty"`
}

// SearchKnowledgeResult wraps GET /retrospective/knowledge/search: {results,count}.
type SearchKnowledgeResult struct {
	Results []retrospective.IncidentKnowledge `json:"results"`
	Count   int                               `json:"count"`
}

// ResourcePostmortemsResult wraps GET /retrospective/resource/:uid/postmortems: {reports,count}.
type ResourcePostmortemsResult struct {
	Reports []retrospective.PostmortemModel `json:"reports"`
	Count   int                             `json:"count"`
}

// Generate generates a postmortem report for the given fingerprint (POST, long-running).
func (a *RetrospectiveAPI) Generate(fingerprint string) (*retrospective.PostmortemReport, error) {
	data, err := a.client.DoLongRunning(context.Background(), "POST", "/api/v1/retrospective/postmortem/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("generating postmortem: %w", err)
	}
	var report retrospective.PostmortemReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// List returns a paginated list of retrospective reports with optional filters.
func (a *RetrospectiveAPI) List(filter RetrospectiveListFilter) (*RetrospectiveListResult, error) {
	params := map[string]string{
		"severity":      filter.Severity,
		"namespace":     filter.Namespace,
		"resource_kind": NormalizeKind(filter.ResourceKind),
		"resource_name": filter.ResourceName,
		"keyword":       filter.Keyword,
		"start_time":    filter.StartTime,
		"end_time":      filter.EndTime,
		"fault_type":    filter.FaultType,
	}
	if filter.Page > 0 {
		params["page"] = strconv.Itoa(filter.Page)
	}
	if filter.PageSize > 0 {
		params["page_size"] = strconv.Itoa(filter.PageSize)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/retrospective/list", params), nil)
	if err != nil {
		return nil, fmt.Errorf("listing retrospectives: %w", err)
	}
	var result RetrospectiveListResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Get retrieves a single retrospective report by fingerprint. GET /history/:fp
// returns PostmortemModel whose report_json holds the serialized PostmortemReport;
// it is unmarshalled a second time into the report.
func (a *RetrospectiveAPI) Get(fingerprint string) (*retrospective.PostmortemReport, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/retrospective/history/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("getting retrospective: %w", err)
	}
	var model retrospective.PostmortemModel
	if err := json.Unmarshal(data, &model); err != nil {
		return nil, err
	}
	var report retrospective.PostmortemReport
	if err := json.Unmarshal([]byte(model.ReportJSON), &report); err != nil {
		return nil, fmt.Errorf("parsing report_json: %w", err)
	}
	return &report, nil
}

// Export returns the postmortem as plain text (Markdown).
func (a *RetrospectiveAPI) Export(fingerprint string) (string, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/retrospective/postmortem/"+fingerprint+"/text", nil)
	if err != nil {
		return "", fmt.Errorf("exporting postmortem: %w", err)
	}
	return string(data), nil
}

// Search searches the retrospective knowledge base.
func (a *RetrospectiveAPI) Search(query, faultType, resourceKind, resourceUID, namespace string, limit int) (*SearchKnowledgeResult, error) {
	params := map[string]string{
		"q":             query,
		"fault_type":    faultType,
		"resource_kind": NormalizeKind(resourceKind),
		"resource_uid":  resourceUID,
		"namespace":     namespace,
	}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/retrospective/knowledge/search", params), nil)
	if err != nil {
		return nil, fmt.Errorf("searching knowledge: %w", err)
	}
	var result SearchKnowledgeResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Update applies manual corrections to a postmortem (PUT, returns updated report).
func (a *RetrospectiveAPI) Update(fingerprint string, req UpdatePostmortemRequest) (*retrospective.PostmortemReport, error) {
	data, err := a.client.Do(context.Background(), "PUT", "/api/v1/retrospective/postmortem/"+fingerprint, req)
	if err != nil {
		return nil, fmt.Errorf("updating postmortem: %w", err)
	}
	var report retrospective.PostmortemReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// Revisions 返回复盘报告的修正留痕（GET /retrospective/revisions/:fingerprint）。
func (a *RetrospectiveAPI) Revisions(fingerprint string) ([]retrospective.PostmortemRevision, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/retrospective/revisions/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("getting postmortem revisions: %w", err)
	}
	var revs []retrospective.PostmortemRevision
	if err := json.Unmarshal(data, &revs); err != nil {
		return nil, err
	}
	return revs, nil
}

// ByResource returns postmortems linked to a resource UID.
func (a *RetrospectiveAPI) ByResource(uid string, limit int) (*ResourcePostmortemsResult, error) {
	params := map[string]string{}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/retrospective/resource/"+uid+"/postmortems", params), nil)
	if err != nil {
		return nil, fmt.Errorf("getting resource postmortems: %w", err)
	}
	var result ResourcePostmortemsResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetTimeline retrieves the incident timeline for a fingerprint.
func (a *RetrospectiveAPI) GetTimeline(fingerprint string) ([]retrospective.TimelineEvent, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/retrospective/timeline/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("getting timeline: %w", err)
	}
	var events []retrospective.TimelineEvent
	if err := json.Unmarshal(data, &events); err != nil {
		return nil, err
	}
	return events, nil
}

// GetCausalChain retrieves the causal chain analysis for a fingerprint.
func (a *RetrospectiveAPI) GetCausalChain(fingerprint string) (*retrospective.CausalChain, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/retrospective/causal-chain/"+fingerprint, nil)
	if err != nil {
		return nil, fmt.Errorf("getting causal chain: %w", err)
	}
	var chain retrospective.CausalChain
	if err := json.Unmarshal(data, &chain); err != nil {
		return nil, err
	}
	return &chain, nil
}

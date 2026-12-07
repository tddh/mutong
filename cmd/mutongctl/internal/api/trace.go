package api

import (
	"context"
	"encoding/json"
	"strconv"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/interfaces"
)

// TraceAPI provides typed access to the Mutong Trace API.
// Responses are bare arrays (controllers/trace_controller.go).
type TraceAPI struct {
	client *client.Client
}

// NewTraceAPI creates a new TraceAPI.
func NewTraceAPI(c *client.Client) *TraceAPI {
	return &TraceAPI{client: c}
}

// QueryTraces queries traces by service/operation/traceId. limit<=0 uses the
// server default (100).
func (a *TraceAPI) QueryTraces(serviceName, operationName, traceID string, limit int) ([]interfaces.Trace, error) {
	params := map[string]string{
		"serviceName":   serviceName,
		"operationName": operationName,
		"traceId":       traceID,
	}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	data, err := a.client.Do(context.Background(), "GET", BuildPath("/api/v1/trace/query", params), nil)
	if err != nil {
		return nil, err
	}
	var traces []interfaces.Trace
	if err := json.Unmarshal(data, &traces); err != nil {
		return nil, err
	}
	return traces, nil
}

// GetSpans returns all spans of a trace.
func (a *TraceAPI) GetSpans(traceID string) ([]interfaces.Span, error) {
	data, err := a.client.Do(context.Background(), "GET",
		BuildPath("/api/v1/trace/spans", map[string]string{"traceId": traceID}), nil)
	if err != nil {
		return nil, err
	}
	var spans []interfaces.Span
	if err := json.Unmarshal(data, &spans); err != nil {
		return nil, err
	}
	return spans, nil
}

// GetServices lists service names seen by the trace backend.
func (a *TraceAPI) GetServices() ([]string, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/trace/services", nil)
	if err != nil {
		return nil, err
	}
	var services []string
	if err := json.Unmarshal(data, &services); err != nil {
		return nil, err
	}
	return services, nil
}

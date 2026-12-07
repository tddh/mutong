package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/models/diagnosis"
)

// DiagnosisAPI provides typed access to the Mutong Diagnosis API.
type DiagnosisAPI struct {
	client *client.Client
}

// NewDiagnosisAPI creates a new DiagnosisAPI.
func NewDiagnosisAPI(c *client.Client) *DiagnosisAPI {
	return &DiagnosisAPI{client: c}
}

// DiagnosisStatus represents the diagnosis service status.
type DiagnosisStatus struct {
	LLM       map[string]interface{} `json:"llm"`
	Diagnosis map[string]interface{} `json:"diagnosis"`
}

// ChatMessage mirrors services/diagnosis/chat_session.go:30-37.
type ChatMessage struct {
	ID         string     `json:"id"`
	Role       string     `json:"role"` // "user" | "assistant" | "system" | "tool_call"
	Content    string     `json:"content"`
	Timestamp  time.Time  `json:"timestamp"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall mirrors services/diagnosis/chat_session.go:40-44.
type ToolCall struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments"`
}

// SessionSummary mirrors services/diagnosis/chat_session.go:430-438.
type SessionSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	ResourceKind string    `json:"resource_kind"`
	ResourceName string    `json:"resource_name"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	Status       int8      `json:"status"`
}

// ChatContextRequest mirrors controllers/diagnosis_controller.go chatContextRequest.
// At least one of alert_fingerprint, resource_kind+resource_name, description must be set.
type ChatContextRequest struct {
	AlertFingerprint string `json:"alert_fingerprint"`
	ResourceKind     string `json:"resource_kind"`
	ResourceName     string `json:"resource_name"`
	Namespace        string `json:"namespace"`
	Description      string `json:"description"`
}

// ChatInitialMessage mirrors the {role,content,timestamp} projection of
// initial_messages in controllers/diagnosis_controller.go chatContext.
type ChatInitialMessage struct {
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
}

// ChatContextResult mirrors the {context, initial_messages} envelope of
// POST /api/v1/diagnosis/chat/context. context is the DiagnosisContext projection
// built by chatContext (snake_case keys); kept as a map for lossless passthrough.
type ChatContextResult struct {
	Context         map[string]interface{} `json:"context"`
	InitialMessages []ChatInitialMessage   `json:"initial_messages"`
}

// ChatAskResult aggregates the NDJSON event stream of POST /api/v1/diagnosis/chat/ask.
// 服务端两条路径（HTTPLLMProvider / Eino）都逐行写 JSON 事件而非单一 JSON 响应：
// token/stream_chunk 携带内容，tool_call/tool_start 携带工具名，
// 结束事件为 {"type":"action","action_type":"exit","session_id":...}（Eino）或 {"type":"done"}（HTTP）。
// 见 controllers/diagnosis_controller.go:901-1023（HTTP）与 1124-1281（Eino）。
type ChatAskResult struct {
	Content   string   `json:"content"`
	ToolsUsed []string `json:"tools_used"`
	SessionID string   `json:"session_id,omitempty"`
}

// ChatSessionsResult mirrors the {sessions,total,limit,offset} envelope of
// GET /api/v1/diagnosis/chat/sessions (controllers/diagnosis_controller.go listSessions).
type ChatSessionsResult struct {
	Sessions []SessionSummary `json:"sessions"`
	Total    int64            `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
}

// ChatSessionDetail mirrors the {session:{id,messages,context,created_at}} envelope
// of GET /api/v1/diagnosis/chat/sessions/:id (controllers/diagnosis_controller.go getSession).
type ChatSessionDetail struct {
	ID        string                 `json:"id"`
	Messages  []ChatMessage          `json:"messages"`
	Context   map[string]interface{} `json:"context"`
	CreatedAt time.Time              `json:"created_at"`
}

// ChatSessionByAlert mirrors the {session_id,context,messages} envelope of
// GET /api/v1/diagnosis/chat/session/by-alert (controllers/diagnosis_controller.go getSessionByAlert).
type ChatSessionByAlert struct {
	SessionID string                 `json:"session_id"`
	Context   map[string]interface{} `json:"context"`
	Messages  []ChatMessage          `json:"messages"`
}

// ChatStatusResult mirrors the {status} envelope of session delete/close endpoints.
type ChatStatusResult struct {
	Status string `json:"status"`
}

// RunDiagnosis triggers a diagnosis for the given request.
func (a *DiagnosisAPI) RunDiagnosis(req diagnosis.DiagnosisRequest) (*diagnosis.DiagnosisResult, error) {
	data, err := a.client.DoLongRunning(context.Background(), "POST", "/api/v1/diagnosis/run", req)
	if err != nil {
		return nil, fmt.Errorf("running diagnosis: %w", err)
	}
	var result diagnosis.DiagnosisResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Rerun invalidates the cached diagnosis and runs a fresh one (fingerprint required).
func (a *DiagnosisAPI) Rerun(req diagnosis.DiagnosisRequest) (*diagnosis.DiagnosisResult, error) {
	data, err := a.client.DoLongRunning(context.Background(), "POST", "/api/v1/diagnosis/rerun", req)
	if err != nil {
		return nil, fmt.Errorf("rerunning diagnosis: %w", err)
	}
	var result diagnosis.DiagnosisResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListTools lists the MCP tool definitions exposed by the diagnosis service.
// ToolDefinition/ParamDef live in models/diagnosis (services/mcp.ListTools returns them).
func (a *DiagnosisAPI) ListTools() ([]diagnosis.ToolDefinition, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/diagnosis/tools", nil)
	if err != nil {
		return nil, fmt.Errorf("listing tools: %w", err)
	}
	var tools []diagnosis.ToolDefinition
	if err := json.Unmarshal(data, &tools); err != nil {
		return nil, err
	}
	return tools, nil
}

// ExecuteMCPTool invokes an MCP tool by name. The server returns the tool output
// as raw JSON when parseable, otherwise {"result": "<text>"}; both are passed
// through verbatim. Execution tools are admin-only and produce proposals.
func (a *DiagnosisAPI) ExecuteMCPTool(name string, args map[string]string) (json.RawMessage, error) {
	if args == nil {
		args = map[string]string{}
	}
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/diagnosis/mcp/tool/"+name, args)
	if err != nil {
		return nil, fmt.Errorf("executing MCP tool %s: %w", name, err)
	}
	return json.RawMessage(data), nil
}

// ChatContext builds a diagnosis chat context and initial messages.
func (a *DiagnosisAPI) ChatContext(req ChatContextRequest) (*ChatContextResult, error) {
	data, err := a.client.Do(context.Background(), "POST", "/api/v1/diagnosis/chat/context", req)
	if err != nil {
		return nil, fmt.Errorf("building chat context: %w", err)
	}
	var result ChatContextResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ChatAsk sends messages to the diagnosis chat (LLM call with tool use).
// The server responds with an NDJSON event stream; events are aggregated into
// content + tools_used + session_id. ctx carries optional resource hints.
func (a *DiagnosisAPI) ChatAsk(sessionID string, messages []ChatMessage, ctx map[string]string) (*ChatAskResult, error) {
	body := map[string]interface{}{
		"session_id": sessionID,
		"messages":   messages,
	}
	if len(ctx) > 0 {
		body["context"] = ctx
	}
	// 服务端逐行写 NDJSON 事件。已知上游缺陷：Eino ADK eventSenderModel 对同一轮
	// 输出可能同时发 Generate 全量事件与流式增量事件（eino@v0.8.13/adk/wrappers.go:269-321），
	// Web UI 同样直接拼接（view/src/diagnosis/diagnosis.js flushTokens）。
	// CLI 与 UI 行为一致：按序拼接；仅跳过「与已聚合内容完全相同」的整段重发。
	var content strings.Builder
	toolsSeen := map[string]bool{}
	var tools []string
	var sid, streamErr string
	err := a.client.DoStream(context.Background(), "POST", "/api/v1/diagnosis/chat/ask", body, func(raw json.RawMessage) bool {
		var ev struct {
			Type       string `json:"type"`
			Content    string `json:"content"`
			Name       string `json:"name"`
			Message    string `json:"message"`
			ActionType string `json:"action_type"`
			SessionID  string `json:"session_id"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return true
		}
		switch ev.Type {
		case "token", "stream_chunk":
			if ev.Content != "" && content.String() != ev.Content {
				content.WriteString(ev.Content)
			}
		case "tool_call", "tool_start":
			if ev.Name != "" && !toolsSeen[ev.Name] {
				toolsSeen[ev.Name] = true
				tools = append(tools, ev.Name)
			}
		case "error":
			streamErr = ev.Message
		case "action":
			if ev.ActionType == "exit" {
				sid = ev.SessionID
				return false
			}
		case "done":
			return false
		}
		return true
	})
	if err != nil {
		return nil, fmt.Errorf("chat ask: %w", err)
	}
	if streamErr != "" {
		return nil, fmt.Errorf("chat ask: server reported error: %s", streamErr)
	}
	return &ChatAskResult{Content: content.String(), ToolsUsed: tools, SessionID: sid}, nil
}

// ListSessions lists the current user's chat sessions (server caps limit at 50).
func (a *DiagnosisAPI) ListSessions(limit, offset int) (*ChatSessionsResult, error) {
	params := map[string]string{}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	if offset > 0 {
		params["offset"] = strconv.Itoa(offset)
	}
	path := BuildPath("/api/v1/diagnosis/chat/sessions", params)
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("listing chat sessions: %w", err)
	}
	var result ChatSessionsResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetSession retrieves a chat session with its messages and context.
func (a *DiagnosisAPI) GetSession(id string) (*ChatSessionDetail, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/diagnosis/chat/sessions/"+id, nil)
	if err != nil {
		return nil, fmt.Errorf("getting chat session: %w", err)
	}
	var resp struct {
		Session ChatSessionDetail `json:"session"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return &resp.Session, nil
}

// DeleteSession permanently deletes a chat session (owner only).
func (a *DiagnosisAPI) DeleteSession(id string) (*ChatStatusResult, error) {
	data, err := a.client.Do(context.Background(), "DELETE", "/api/v1/diagnosis/chat/sessions/"+id, nil)
	if err != nil {
		return nil, fmt.Errorf("deleting chat session: %w", err)
	}
	var result ChatStatusResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SessionByAlert finds the active chat session bound to an alert fingerprint.
func (a *DiagnosisAPI) SessionByAlert(fingerprint string) (*ChatSessionByAlert, error) {
	path := BuildPath("/api/v1/diagnosis/chat/session/by-alert", map[string]string{
		"alert_fingerprint": fingerprint,
	})
	data, err := a.client.Do(context.Background(), "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("getting session by alert: %w", err)
	}
	var result ChatSessionByAlert
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CloseChat closes an active chat session.
func (a *DiagnosisAPI) CloseChat(sessionID string) (*ChatStatusResult, error) {
	data, err := a.client.Do(context.Background(), "DELETE", "/api/v1/diagnosis/chat/"+sessionID, nil)
	if err != nil {
		return nil, fmt.Errorf("closing chat session: %w", err)
	}
	var result ChatStatusResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetStatus retrieves the diagnosis service status.
func (a *DiagnosisAPI) GetStatus() (*DiagnosisStatus, error) {
	data, err := a.client.Do(context.Background(), "GET", "/api/v1/diagnosis/status", nil)
	if err != nil {
		return nil, fmt.Errorf("getting diagnosis status: %w", err)
	}
	var status DiagnosisStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

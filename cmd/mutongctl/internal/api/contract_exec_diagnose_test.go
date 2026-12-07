package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	diagmodel "gitee.com/tddh/mutong/models/diagnosis"
	execmodel "gitee.com/tddh/mutong/models/executor"
)

// A 层契约：CLI DTO 直接复用服务端 models 类型，marshal 真实结构后必须能无损解析。

func TestContractExecutorAuditLogRoundTrip(t *testing.T) {
	logs := []execmodel.AuditLog{{
		ID: "audit-1",
		Plan: execmodel.ExecutionPlan{
			ID:                 "plan-1",
			Action:             execmodel.ActionUpdateDeploymentImage,
			Target:             "prod/api",
			Namespace:          "prod",
			ResourceName:       "api",
			Kind:               "Deployment",
			Fingerprint:        "fp-1",
			Risk:               execmodel.RiskMedium,
			Image:              "registry/api:v2",
			ContainerName:      "api",
			Revision:           3,
			ExpectedGeneration: 7,
			CreatedAt:          time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		Result: execmodel.ExecutionResult{
			Success:   true,
			Message:   "image updated",
			AuditID:   "audit-1",
			Timestamp: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC),
		},
		AutoExecuted: false,
		ApprovedBy:   "ops",
		Timestamp:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	payload, err := json.Marshal(logs)
	if err != nil {
		t.Fatal(err)
	}
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	a := NewExecutorAPI(client.NewClient(srv.URL, "token", "test"))
	got, err := a.GetAuditLogs("update_deployment_image", "prod", "false", "fp-1")
	if err != nil {
		t.Fatalf("GetAuditLogs: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 audit log, got %d", len(got))
	}
	l := got[0]
	if l.ID != "audit-1" || l.ApprovedBy != "ops" || !l.Result.Success ||
		l.Plan.Action != execmodel.ActionUpdateDeploymentImage ||
		l.Plan.Kind != "Deployment" || l.Plan.ExpectedGeneration != 7 ||
		l.Plan.Image != "registry/api:v2" || !l.Timestamp.Equal(logs[0].Timestamp) {
		t.Errorf("audit log fields lost in round trip: %+v", l)
	}
	// 四个过滤参数都必须经 BuildPath 转义后透传。
	for _, want := range []string{"action=update_deployment_image", "namespace=prod", "autoExecuted=false", "fingerprint=fp-1"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q missing %q", gotQuery, want)
		}
	}
}

func TestContractExecutorApproveAndToggleAndDiagnoseExecute(t *testing.T) {
	result := execmodel.ExecutionResult{Success: true, Message: "approved and executed", AuditID: "audit-9", Timestamp: time.Now()}
	resultPayload, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	diagResult := diagmodel.DiagnosisResult{
		ID:      "diag-9",
		Summary: "image pull backoff",
		RootCauses: []diagmodel.RootCause{
			{ResourceType: "Pod", ResourceName: "api-x", Namespace: "prod", Confidence: 0.8, Evidence: []string{"ErrImagePull"}},
		},
	}
	var gotMethod, gotPath, gotToggleBody, gotDiagBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/approve"):
			_, _ = w.Write(resultPayload)
		case strings.HasSuffix(r.URL.Path, "/toggle"):
			buf, _ := io.ReadAll(r.Body)
			gotToggleBody = string(buf)
			// 服务端 toggleAutoMode 原样回显请求的 autoMode。
			_, _ = w.Write(buf)
		case strings.HasSuffix(r.URL.Path, "/diagnose-and-execute"):
			buf, _ := io.ReadAll(r.Body)
			gotDiagBody = string(buf)
			// 服务端 diagnoseAndExecute envelope：{diagnosis, execution}，execution 可为 null。
			envelope, merr := json.Marshal(map[string]any{"diagnosis": diagResult, "execution": nil})
			if merr != nil {
				t.Error(merr)
			}
			_, _ = w.Write(envelope)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	a := NewExecutorAPI(client.NewClient(srv.URL, "token", "test"))

	gotResult, err := a.Approve("audit-9")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if gotMethod != "POST" || gotPath != "/api/v1/executor/audit/audit-9/approve" {
		t.Errorf("approve sent %s %s", gotMethod, gotPath)
	}
	if !gotResult.Success || gotResult.AuditID != "audit-9" {
		t.Errorf("approve result lost fields: %+v", gotResult)
	}

	toggle, err := a.Toggle(true)
	if err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	if gotPath != "/api/v1/executor/toggle" || !strings.Contains(gotToggleBody, `"autoMode":true`) {
		t.Errorf("toggle sent %s body=%s", gotPath, gotToggleBody)
	}
	if !toggle.AutoMode {
		t.Errorf("toggle result autoMode=false, want true")
	}

	req := diagmodel.DiagnosisRequest{Fingerprint: "fp-9", Namespace: "prod", ResourceKind: "Pod", ResourceName: "api-x"}
	de, err := a.DiagnoseAndExecute(req)
	if err != nil {
		t.Fatalf("DiagnoseAndExecute: %v", err)
	}
	if gotPath != "/api/v1/executor/diagnose-and-execute" {
		t.Errorf("diagnose-and-execute sent %s", gotPath)
	}
	var sentReq diagmodel.DiagnosisRequest
	if err := json.Unmarshal([]byte(gotDiagBody), &sentReq); err != nil {
		t.Fatal(err)
	}
	if sentReq.Fingerprint != "fp-9" || sentReq.ResourceKind != "Pod" {
		t.Errorf("request body lost fields: %+v", sentReq)
	}
	if de.Execution != nil {
		t.Errorf("execution should be nil when server returns null, got %+v", de.Execution)
	}
	if de.Diagnosis == nil || de.Diagnosis.ID != "diag-9" || len(de.Diagnosis.RootCauses) != 1 {
		t.Errorf("diagnosis lost fields: %+v", de.Diagnosis)
	}
}

func TestContractDiagnosisResultRoundTrip(t *testing.T) {
	result := diagmodel.DiagnosisResult{
		ID:        "diag-1",
		Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Summary:   "OOMKilled",
		Request:   diagmodel.DiagnosisRequest{Fingerprint: "fp-1", Namespace: "prod"},
		RootCauses: []diagmodel.RootCause{
			{ResourceType: "Pod", ResourceName: "api-x", Namespace: "prod", Confidence: 0.95, Evidence: []string{"OOMKilled"}},
		},
		Impact: diagmodel.ImpactAssessment{
			Severity:          "critical",
			BlastRadius:       2,
			AffectedResources: []string{"prod/api-x"},
			DirectImpact:      []diagmodel.ResourceRef{{UID: "u1", Kind: "Pod", Name: "api-x", Namespace: "prod"}},
			UserFacingImpact:  true,
		},
		Remediations: []diagmodel.RemediationSuggestion{
			{Action: "update_resource_limits", Description: "raise memory limit", RiskLevel: "medium", AutoFixable: true},
		},
		TopologySnapshot: &diagmodel.TopologySnapshot{
			Nodes: []diagmodel.TopologyNode{{UID: "u1", Kind: "Pod", Name: "api-x", Namespace: "prod"}},
			Edges: []diagmodel.TopologyEdge{{From: "u1", To: "u2", Type: "owned_by"}},
		},
		RelatedAlerts: []string{"fp-2"},
		Metrics:       []diagmodel.MetricEntry{{ResourceKind: "Pod", ResourceName: "api-x", MetricName: "memory_usage", Value: 0.99}},
		RecentLogs:    []diagmodel.LogEntry{{Timestamp: "2026-01-01T00:00:00Z", Level: "error", Message: "oom", Pod: "api-x", Namespace: "prod", Container: "api"}},
	}
	payload, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var gotBody diagmodel.DiagnosisRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	a := NewDiagnosisAPI(client.NewClient(srv.URL, "token", "test"))
	got, err := a.RunDiagnosis(diagmodel.DiagnosisRequest{Fingerprint: "fp-1", Namespace: "prod", Query: "why oom"})
	if err != nil {
		t.Fatalf("RunDiagnosis: %v", err)
	}
	if gotBody.Fingerprint != "fp-1" || gotBody.Namespace != "prod" || gotBody.Query != "why oom" {
		t.Errorf("request body lost fields: %+v", gotBody)
	}
	if got.ID != "diag-1" || len(got.RootCauses) != 1 || got.RootCauses[0].Evidence[0] != "OOMKilled" ||
		got.Impact.Severity != "critical" || len(got.Impact.DirectImpact) != 1 ||
		len(got.Remediations) != 1 || !got.Remediations[0].AutoFixable ||
		got.TopologySnapshot == nil || len(got.TopologySnapshot.Nodes) != 1 ||
		len(got.Metrics) != 1 || len(got.RecentLogs) != 1 {
		t.Errorf("diagnosis result lost fields: %+v", got)
	}
}

func TestContractDiagnosisRerunAndTools(t *testing.T) {
	result := diagmodel.DiagnosisResult{ID: "diag-2", Summary: "fresh"}
	resultPayload, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	tools := []diagmodel.ToolDefinition{
		{Name: "get_pod_logs", Description: "fetch pod logs", Parameters: []diagmodel.ParamDef{
			{Name: "namespace", Required: true, Description: "ns"},
			{Name: "pod", Required: true, Description: "pod name"},
		}},
	}
	toolsPayload, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(gotPath, "/tools") {
			_, _ = w.Write(toolsPayload)
		} else {
			_, _ = w.Write(resultPayload)
		}
	}))
	defer srv.Close()

	a := NewDiagnosisAPI(client.NewClient(srv.URL, "token", "test"))
	got, err := a.Rerun(diagmodel.DiagnosisRequest{Fingerprint: "fp-2"})
	if err != nil {
		t.Fatalf("Rerun: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/rerun" || got.ID != "diag-2" {
		t.Errorf("rerun path=%s result=%+v", gotPath, got)
	}
	gotTools, err := a.ListTools()
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/tools" {
		t.Errorf("tools path=%s", gotPath)
	}
	if len(gotTools) != 1 || gotTools[0].Name != "get_pod_logs" || len(gotTools[0].Parameters) != 2 || !gotTools[0].Parameters[0].Required {
		t.Errorf("tool definitions lost fields: %+v", gotTools)
	}
}

func TestContractDiagnosisMCPToolPassthrough(t *testing.T) {
	// 服务端 executeMCPTool：JSON 可解析→原样返回；否则 {result: string}。
	toolOut := diagmodel.WorkloadContext{ControllerKind: "Deployment", ControllerName: "api", Namespace: "prod", TotalPods: 3, HealthyPods: 2}
	jsonPayload, err := json.Marshal(toolOut)
	if err != nil {
		t.Fatal(err)
	}
	var gotArgs map[string]string
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotArgs)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(gotPath, "/plain_tool") {
			textPayload, merr := json.Marshal(map[string]string{"result": "plain text output"})
			if merr != nil {
				t.Error(merr)
			}
			_, _ = w.Write(textPayload)
			return
		}
		_, _ = w.Write(jsonPayload)
	}))
	defer srv.Close()

	a := NewDiagnosisAPI(client.NewClient(srv.URL, "token", "test"))
	raw, err := a.ExecuteMCPTool("get_ownership_chain", map[string]string{"namespace": "prod", "name": "api"})
	if err != nil {
		t.Fatalf("ExecuteMCPTool: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/mcp/tool/get_ownership_chain" {
		t.Errorf("mcp path=%s", gotPath)
	}
	if gotArgs["namespace"] != "prod" || gotArgs["name"] != "api" {
		t.Errorf("tool args lost: %+v", gotArgs)
	}
	var gotCtx diagmodel.WorkloadContext
	if err := json.Unmarshal(raw, &gotCtx); err != nil {
		t.Fatalf("raw output not parseable: %v", err)
	}
	if gotCtx.ControllerName != "api" || gotCtx.TotalPods != 3 {
		t.Errorf("tool output lost fields: %+v", gotCtx)
	}

	raw, err = a.ExecuteMCPTool("plain_tool", nil)
	if err != nil {
		t.Fatalf("ExecuteMCPTool plain: %v", err)
	}
	var wrapped struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil || wrapped.Result != "plain text output" {
		t.Errorf("plain tool envelope lost: raw=%s err=%v", raw, err)
	}
}

func TestContractDiagnosisChatContextAndAsk(t *testing.T) {
	initial := ChatMessage{ID: "msg_initial", Role: "assistant", Content: "根因分析已完成", Timestamp: time.Now()}
	var gotCtxReq ChatContextRequest
	var gotAskBody struct {
		SessionID string        `json:"session_id"`
		Messages  []ChatMessage `json:"messages"`
		Context   struct {
			ResourceKind string `json:"resource_kind"`
			ResourceName string `json:"resource_name"`
			Namespace    string `json:"namespace"`
		} `json:"context"`
	}
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(gotPath, "/chat/context"):
			_ = json.NewDecoder(r.Body).Decode(&gotCtxReq)
			// 服务端 chatContext envelope：{context, initial_messages:[{role,content,timestamp}]}。
			payload, merr := json.Marshal(map[string]any{
				"context": map[string]any{"resource_kind": "Pod", "resource_name": "api-x", "namespace": "prod"},
				"initial_messages": []map[string]any{
					{"role": initial.Role, "content": initial.Content, "timestamp": initial.Timestamp},
				},
			})
			if merr != nil {
				t.Error(merr)
			}
			_, _ = w.Write(payload)
		case strings.HasSuffix(gotPath, "/chat/ask"):
			_ = json.NewDecoder(r.Body).Decode(&gotAskBody)
			// 服务端真实响应是 NDJSON 事件流（controllers/diagnosis_controller.go:1124-1281 Eino 路径）：
			// stream_chunk 携带内容、tool_call 携带工具名、结束为 action/exit 带 session_id。
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(`{"type":"tool_call","name":"get_resource_metrics"}` + "\n"))
			_, _ = w.Write([]byte(`{"type":"stream_chunk","content":"建议"}` + "\n"))
			_, _ = w.Write([]byte(`{"type":"stream_chunk","content":"扩容"}` + "\n"))
			_, _ = w.Write([]byte(`{"type":"action","action_type":"exit","session_id":"sess-1"}` + "\n"))
		default:
			t.Errorf("unexpected path %s", gotPath)
		}
	}))
	defer srv.Close()

	a := NewDiagnosisAPI(client.NewClient(srv.URL, "token", "test"))
	ctxResult, err := a.ChatContext(ChatContextRequest{AlertFingerprint: "fp-1", Namespace: "prod"})
	if err != nil {
		t.Fatalf("ChatContext: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/chat/context" {
		t.Errorf("context path=%s", gotPath)
	}
	if gotCtxReq.AlertFingerprint != "fp-1" || gotCtxReq.Namespace != "prod" {
		t.Errorf("context request lost fields: %+v", gotCtxReq)
	}
	if ctxResult.Context["resource_name"] != "api-x" || len(ctxResult.InitialMessages) != 1 ||
		ctxResult.InitialMessages[0].Role != "assistant" || ctxResult.InitialMessages[0].Content != initial.Content {
		t.Errorf("context result lost fields: %+v", ctxResult)
	}

	userMsg := ChatMessage{ID: "msg_user_1", Role: "user", Content: "怎么办", Timestamp: time.Now()}
	askResult, err := a.ChatAsk("sess-1", []ChatMessage{userMsg}, map[string]string{"resource_kind": "Pod", "resource_name": "api-x", "namespace": "prod"})
	if err != nil {
		t.Fatalf("ChatAsk: %v", err)
	}
	if gotAskBody.SessionID != "sess-1" || len(gotAskBody.Messages) != 1 ||
		gotAskBody.Messages[0].Role != "user" || gotAskBody.Messages[0].Content != "怎么办" ||
		gotAskBody.Context.ResourceKind != "Pod" || gotAskBody.Context.Namespace != "prod" {
		t.Errorf("ask request lost fields: %+v", gotAskBody)
	}
	if askResult.Content != "建议扩容" || len(askResult.ToolsUsed) != 1 || askResult.ToolsUsed[0] != "get_resource_metrics" || askResult.SessionID != "sess-1" {
		t.Errorf("ask result lost fields: %+v", askResult)
	}
}

func TestContractDiagnosisChatSessions(t *testing.T) {
	summary := SessionSummary{
		ID: "sess-1", Title: "api OOM", ResourceKind: "Pod", ResourceName: "api-x",
		CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), LastActiveAt: time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC), Status: 1,
	}
	msg := ChatMessage{ID: "m1", Role: "user", Content: "hi", Timestamp: time.Now()}
	var gotMethod, gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		var payload []byte
		var merr error
		switch {
		case gotPath == "/api/v1/diagnosis/chat/sessions":
			payload, merr = json.Marshal(map[string]any{"sessions": []SessionSummary{summary}, "total": 1, "limit": 10, "offset": 5})
		case strings.HasPrefix(gotPath, "/api/v1/diagnosis/chat/sessions/"):
			if gotMethod == "DELETE" {
				// 服务端 deleteSession：{status:"deleted"}。
				payload, merr = json.Marshal(map[string]string{"status": "deleted"})
			} else {
				payload, merr = json.Marshal(map[string]any{"session": map[string]any{
					"id": "sess-1", "messages": []ChatMessage{msg},
					"context": map[string]any{"resource_kind": "Pod"}, "created_at": summary.CreatedAt,
				}})
			}
		case gotPath == "/api/v1/diagnosis/chat/session/by-alert":
			payload, merr = json.Marshal(map[string]any{"session_id": "sess-1", "context": map[string]any{"resource_kind": "Pod"}, "messages": []ChatMessage{msg}})
		case strings.HasPrefix(gotPath, "/api/v1/diagnosis/chat/"):
			payload, merr = json.Marshal(map[string]string{"status": "closed"})
		default:
			t.Errorf("unexpected path %s", gotPath)
		}
		if merr != nil {
			t.Error(merr)
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	a := NewDiagnosisAPI(client.NewClient(srv.URL, "token", "test"))

	list, err := a.ListSessions(10, 5)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if gotQuery != "limit=10&offset=5" {
		t.Errorf("sessions query=%q", gotQuery)
	}
	if list.Total != 1 || list.Limit != 10 || list.Offset != 5 || len(list.Sessions) != 1 ||
		list.Sessions[0].ID != "sess-1" || list.Sessions[0].Title != "api OOM" || list.Sessions[0].Status != 1 {
		t.Errorf("sessions result lost fields: %+v", list)
	}

	detail, err := a.GetSession("sess-1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/chat/sessions/sess-1" || detail.ID != "sess-1" ||
		len(detail.Messages) != 1 || detail.Context["resource_kind"] != "Pod" || !detail.CreatedAt.Equal(summary.CreatedAt) {
		t.Errorf("session detail lost fields: path=%s %+v", gotPath, detail)
	}

	byAlert, err := a.SessionByAlert("fp-1")
	if err != nil {
		t.Fatalf("SessionByAlert: %v", err)
	}
	if gotPath != "/api/v1/diagnosis/chat/session/by-alert" || gotQuery != "alert_fingerprint=fp-1" ||
		byAlert.SessionID != "sess-1" || len(byAlert.Messages) != 1 {
		t.Errorf("by-alert lost fields: path=%s query=%s %+v", gotPath, gotQuery, byAlert)
	}

	del, err := a.DeleteSession("sess-1")
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if gotMethod != "DELETE" || gotPath != "/api/v1/diagnosis/chat/sessions/sess-1" || del.Status != "deleted" {
		t.Errorf("delete: %s %s status=%q", gotMethod, gotPath, del.Status)
	}

	closed, err := a.CloseChat("sess-1")
	if err != nil {
		t.Fatalf("CloseChat: %v", err)
	}
	if gotMethod != "DELETE" || gotPath != "/api/v1/diagnosis/chat/sess-1" || closed.Status != "closed" {
		t.Errorf("close: %s %s status=%q", gotMethod, gotPath, closed.Status)
	}
}

// B 层错误路径：真实 ExecutorController 构造依赖 *executorpkg.K8sExecutor（过重），
// 这里用 httptest 手写服务端错误响应（403/409 文案与 controllers/executor_controller.go
// 一致），断言 CLI 错误提示。这是错误路径测试，不是臆造成功载荷。

func TestContractExecutorAdminGate403(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		// requireAdminKey 的两种 403 文案（controllers/executor_controller.go:65-74）。
		_, _ = w.Write([]byte(`{"error":"admin key required for this operation"}`))
	}))
	defer srv.Close()

	a := NewExecutorAPI(client.NewClient(srv.URL, "token", "test"))
	calls := []struct {
		name string
		call func() error
	}{
		{"execute", func() error {
			_, err := a.Execute(execmodel.ExecutionPlan{Action: execmodel.ActionRestartPod})
			return err
		}},
		{"approve", func() error { _, err := a.Approve("audit-1"); return err }},
		{"toggle", func() error { _, err := a.Toggle(true); return err }},
		{"diagnose-and-execute", func() error {
			_, err := a.DiagnoseAndExecute(diagmodel.DiagnosisRequest{Fingerprint: "fp"})
			return err
		}},
	}
	for _, tc := range calls {
		err := tc.call()
		if err == nil {
			t.Fatalf("%s: expected 403 error", tc.name)
		}
		msg := err.Error()
		if !strings.Contains(msg, "admin") || !strings.Contains(msg, "--admin-key") {
			t.Errorf("%s: error should hint admin/--admin-key, got: %s", tc.name, msg)
		}
		if !strings.Contains(msg, "admin key required for this operation") {
			t.Errorf("%s: server error detail should pass through, got: %s", tc.name, msg)
		}
	}
}

func TestContractExecutorApprove409Semantics(t *testing.T) {
	// approveAudit 的三种 409 文案（controllers/executor_controller.go:126-137）。
	conflicts := []string{
		"该计划已执行成功，无需审批",
		"该计划已作废（告警已恢复），不可审批执行",
		"该计划已被审批: ops",
	}
	for _, conflict := range conflicts {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			payload, _ := json.Marshal(map[string]string{"error": conflict})
			_, _ = w.Write(payload)
		}))
		a := NewExecutorAPI(client.NewClient(srv.URL, "token", "test"))
		_, err := a.Approve("audit-1")
		srv.Close()
		if err == nil {
			t.Fatalf("expected 409 error for %q", conflict)
		}
		msg := err.Error()
		if !strings.Contains(msg, "status=409") || !strings.Contains(msg, conflict) {
			t.Errorf("409 message must pass through verbatim, got: %s", msg)
		}
	}
}

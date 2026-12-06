package diagnosis

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/models/diagnosis"
)

func TestHTTPLLMProvider_AnthropicCompat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" {
			t.Error("expected x-api-key header")
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("expected anthropic-version 2023-06-01, got %s", r.Header.Get("anthropic-version"))
		}

		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"content": []map[string]string{
				{"type": "text", "text": `{"root_cause":"Pod OOMKilled","confidence":0.9,"evidence":["memory limit exceeded"],"remediation":{"action":"Increase memory limit","description":"Pod exceeded memory limit","steps":["Edit deployment","Increase limits.memory"],"risk_level":"low","auto_fixable":false}}`},
			},
		})
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("anthropic", "claude-sonnet-4-20250514", "test-key", server.URL, 30)
	result, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{
		Alert: map[string]string{"alertname": "OOMKilled"},
		TopologySnapshot: &diagnosis.TopologySnapshot{
			Nodes: []diagnosis.TopologyNode{{UID: "uid-1", Kind: "Pod", Name: "test-pod", Namespace: "default"}},
			Edges: []diagnosis.TopologyEdge{{From: "uid-1", To: "uid-2", Type: "RunsOn"}},
		},
		ImpactAssessment: &diagnosis.ImpactAssessment{
			Severity:         "critical",
			BlastRadius:      3,
			UserFacingImpact: true,
		},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RootCause != "Pod OOMKilled" {
		t.Errorf("expected root cause 'Pod OOMKilled', got %q", result.RootCause)
	}
	if result.Confidence != 0.9 {
		t.Errorf("expected confidence 0.9, got %f", result.Confidence)
	}
	if len(result.Evidence) != 1 || result.Evidence[0] != "memory limit exceeded" {
		t.Errorf("unexpected evidence: %v", result.Evidence)
	}
}

func TestHTTPLLMProvider_OpenAICompat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("expected Bearer test-key, got %s", r.Header.Get("Authorization"))
		}

		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"message": map[string]string{
						"content": `{"root_cause":"Node disk pressure","confidence":0.85,"evidence":["disk usage > 90%"],"remediation":{"action":"Clean up disk","description":"Node running out of disk space","steps":["Remove unused images","Clean logs"],"risk_level":"medium","auto_fixable":false}}`,
					},
				},
			},
		})
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	result, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{
		Alert:            map[string]string{"alertname": "NodeDiskPressure"},
		TopologySnapshot: &diagnosis.TopologySnapshot{Nodes: []diagnosis.TopologyNode{}},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RootCause != "Node disk pressure" {
		t.Errorf("expected 'Node disk pressure', got %q", result.RootCause)
	}
}

func TestHTTPLLMProvider_UnsupportedProvider(t *testing.T) {
	provider := NewHTTPLLMProvider("unknown", "model", "key", "", 30)
	_, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{})
	if err == nil {
		t.Fatal("expected error for unsupported provider")
	}
}

func TestHTTPLLMProvider_APIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"invalid api key"}`))
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("anthropic", "claude-sonnet-4-20250514", "bad-key", server.URL, 30)
	_, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{})
	if err == nil {
		t.Fatal("expected error for API failure")
	}
}

func TestHTTPLLMProvider_EnvVarAPIKey(t *testing.T) {
	t.Setenv("TEST_API_KEY", "env-resolved-key")
	provider := NewHTTPLLMProvider("anthropic", "claude-sonnet-4-20250514", "$TEST_API_KEY", "", 30)
	if provider.apiKey != "env-resolved-key" {
		t.Errorf("expected env-resolved key, got %q", provider.apiKey)
	}
}

func TestHTTPLLMProvider_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"content":[{"type":"text","text":"not valid json"}]}`))
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("anthropic", "claude-sonnet-4-20250514", "test-key", server.URL, 30)
	_, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{})
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

// CODE-03：工具调用参数解析失败必须报错，不能静默当成空参数
func TestParseToolCallArgs(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    map[string]string
		wantErr bool
	}{
		{"empty args", "", map[string]string{}, false},
		{"blank args", "   ", map[string]string{}, false},
		{"empty object", "{}", map[string]string{}, false},
		{"null", "null", map[string]string{}, false},
		{"string args", `{"namespace":"default","pod":"p1"}`, map[string]string{"namespace": "default", "pod": "p1"}, false},
		{"malformed", `{"namespace":`, nil, true},
		{"not an object", `["a"]`, nil, true},
		{"non string value", `{"replicas":3}`, nil, true},
	}
	for _, tc := range cases {
		got, err := parseToolCallArgs(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %v", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error %v", tc.name, err)
			continue
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
			continue
		}
		for k, v := range tc.want {
			if got[k] != v {
				t.Errorf("%s: arg %q = %q, want %q", tc.name, k, got[k], v)
			}
		}
	}
}

func newToolCallServer(t *testing.T, arguments string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"message": map[string]interface{}{
						"content": "",
						"tool_calls": []map[string]interface{}{
							{
								"id": "call-1",
								"function": map[string]string{
									"name":      "get_pod_metrics",
									"arguments": arguments,
								},
							},
						},
					},
					"finish_reason": "tool_calls",
				},
			},
		})
	}))
}

func TestDiagnoseChatWithToolsRejectsMalformedArgs(t *testing.T) {
	server := newToolCallServer(t, `{"namespace":`)
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	resp, err := provider.DiagnoseChatWithTools(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	if err == nil {
		t.Fatalf("expected error for malformed tool arguments, got %+v", resp)
	}
	if resp != nil {
		t.Errorf("no response should be returned on parse failure, got %+v", resp)
	}
}

func TestDiagnoseChatWithToolsParsesArgs(t *testing.T) {
	server := newToolCallServer(t, `{"namespace":"default","pod":"p1"}`)
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	resp, err := provider.DiagnoseChatWithTools(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(resp.ToolCalls))
	}
	if resp.ToolCalls[0].Arguments["namespace"] != "default" || resp.ToolCalls[0].Arguments["pod"] != "p1" {
		t.Errorf("unexpected arguments: %v", resp.ToolCalls[0].Arguments)
	}
}

// 无参工具调用（arguments 为空串）仍然合法
func TestDiagnoseChatWithToolsEmptyArgs(t *testing.T) {
	server := newToolCallServer(t, "")
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	resp, err := provider.DiagnoseChatWithTools(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("no-arg tool call must stay valid: %v", err)
	}
	if len(resp.ToolCalls) != 1 || len(resp.ToolCalls[0].Arguments) != 0 {
		t.Errorf("expected a single no-arg tool call, got %+v", resp.ToolCalls)
	}
}

// ---- P2 埋点：HTTP provider 的 token 与耗时 ----

func decodeRequestBody(t *testing.T, r *http.Request) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatalf("解析请求体失败: %v", err)
	}
	return body
}

func assertIncludeUsage(t *testing.T, body map[string]interface{}) {
	t.Helper()
	opts, ok := body["stream_options"].(map[string]interface{})
	if !ok {
		t.Fatalf("流式请求必须带 stream_options，got %v", body["stream_options"])
	}
	if opts["include_usage"] != true {
		t.Fatalf("stream_options.include_usage 必须为 true，got %v", opts["include_usage"])
	}
}

// OpenAI 非流式：响应带真实 usage 时记 token，并记一次耗时。
func TestDiagnoseOpenAI_RecordsUsageAndDuration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{
				"message": map[string]string{"content": `{"root_cause":"x","confidence":0.5,"evidence":[],"remediation":{"action":"a","description":"d","steps":[],"risk_level":"low","auto_fixable":false}}`},
			}},
			"usage": map[string]int{"prompt_tokens": 31, "completion_tokens": 12, "total_tokens": 43},
		})
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)
	baseCall := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "success"})

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{}); err != nil {
		t.Fatalf("Diagnose 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 31 || gotOut-baseOut != 12 {
		t.Fatalf("token 应 +31/+12，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
	if got := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "success"}) - baseCall; got != 1 {
		t.Fatalf("成功调用应 +1，got %v", got)
	}
}

// HTTP 调用失败也必须记 result=error，不能只记耗时。
func TestDiagnoseOpenAI_RecordsCallResultError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	base := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "error"})
	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{}); err == nil {
		t.Fatal("Diagnose 应返回错误")
	}
	if got := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "error"}) - base; got != 1 {
		t.Fatalf("失败调用应 +1，got %v", got)
	}
}
func TestDiagnoseAnthropic_RecordsUsageAndDuration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"content": []map[string]string{{"type": "text", "text": `{"root_cause":"x","confidence":0.5,"evidence":[],"remediation":{"action":"a","description":"d","steps":[],"risk_level":"low","auto_fixable":false}}`}},
			"usage":   map[string]int{"input_tokens": 21, "output_tokens": 5},
		})
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("anthropic", "claude", "test-key", server.URL, 30)
	if _, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{}); err != nil {
		t.Fatalf("Diagnose 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 21 || gotOut-baseOut != 5 {
		t.Fatalf("token 应 +21/+5，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
}

// 响应无 usage：只记耗时，绝不估算 token。
func TestDiagnoseOpenAI_NoUsageNoTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{
				"message": map[string]string{"content": `{"root_cause":"x","confidence":0.5,"evidence":[],"remediation":{"action":"a","description":"d","steps":[],"risk_level":"low","auto_fixable":false}}`},
			}},
		})
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{}); err != nil {
		t.Fatalf("Diagnose 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("无 usage 不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
}

// OpenAI 流式：请求必须带 stream_options.include_usage，且解析 choices 为空的 usage chunk。
func TestDiagnoseOpenAIStream_ParsesUsageChunk(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertIncludeUsage(t, decodeRequestBody(t, r))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":13,\"completion_tokens\":4,\"total_tokens\":17}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	var got string
	if err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		got += token
		return nil
	}); err != nil {
		t.Fatalf("DiagnoseStream 失败: %v", err)
	}
	if got != "hi" {
		t.Fatalf("流内容必须原样回调，got %q", got)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 13 || gotOut-baseOut != 4 {
		t.Fatalf("token 应 +13/+4，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("全流耗时应 +1，got %v", got)
	}
}

// Anthropic 流式：message_start 给 input_tokens，message_delta 给 output_tokens。
func TestDiagnoseAnthropicStream_ParsesUsageEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":17,\"output_tokens\":0}}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"he\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("anthropic", "claude", "test-key", server.URL, 30)
	var got string
	if err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		got += token
		return nil
	}); err != nil {
		t.Fatalf("DiagnoseStream 失败: %v", err)
	}
	if got != "he" {
		t.Fatalf("流内容必须原样回调，got %q", got)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 17 || gotOut-baseOut != 9 {
		t.Fatalf("token 应 +17/+9，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("全流耗时应 +1，got %v", got)
	}
}

// 带工具的非流式聊天：响应 usage 记 token。
func TestDiagnoseChatWithTools_RecordsUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{
				"message":       map[string]interface{}{"content": ""},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 40, "completion_tokens": 6},
		})
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.DiagnoseChatWithTools(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil); err != nil {
		t.Fatalf("DiagnoseChatWithTools 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 40 || gotOut-baseOut != 6 {
		t.Fatalf("token 应 +40/+6，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
}

// 带工具的流式聊天：usage chunk 的 choices 为空，必须在 choices 守卫之前读取。
func TestDiagnoseChatWithToolsStream_ParsesUsageChunkAfterFinish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertIncludeUsage(t, decodeRequestBody(t, r))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":52,\"completion_tokens\":8}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	var content string
	resp, err := provider.DiagnoseChatWithToolsStream(context.Background(),
		[]ChatMessage{{Role: "user", Content: "hi"}}, nil,
		StreamCallback{OnToken: func(token string) { content += token }})
	if err != nil {
		t.Fatalf("DiagnoseChatWithToolsStream 失败: %v", err)
	}
	if content != "hi" || resp.Content != "hi" {
		t.Fatalf("流内容必须保留，callback=%q resp=%q", content, resp.Content)
	}
	if resp.FinishReason != "stop" {
		t.Fatalf("finish_reason 必须保留，got %q", resp.FinishReason)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 52 || gotOut-baseOut != 8 {
		t.Fatalf("token 应 +52/+8，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("全流耗时应 +1，got %v", got)
	}
}

// 复盘洞察：真实 usage 记 token。
func TestGeneratePostmortemInsights_RecordsUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{
				"message": map[string]string{"content": `{"lessons_learned":["a"],"action_items":[{"description":"d","owner":"o","priority":"high"}],"resolution":"r"}`},
			}},
			"usage": map[string]int{"prompt_tokens": 61, "completion_tokens": 3},
		})
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.GeneratePostmortemInsights(context.Background(), interfaces.PostmortemInsightsPrompt{}); err != nil {
		t.Fatalf("GeneratePostmortemInsights 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 61 || gotOut-baseOut != 3 {
		t.Fatalf("token 应 +61/+3，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
}

// 调用失败（HTTP 非 200）也要记耗时，且不得记 token。
func TestDiagnoseOpenAI_ErrorRecordsDurationOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"boom"}`)
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.Diagnose(context.Background(), interfaces.DiagnosisPrompt{}); err == nil {
		t.Fatal("应返回错误")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("失败调用不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("失败调用也应记耗时，got %v", got)
	}
}

// ---- P2 修复：stream_options 400 降级重试 + 流式错误仍记真实 usage ----

const streamOptionsRejectBody = `{"error":{"message":"Unrecognized request argument supplied: stream_options","type":"invalid_request_error"}}`

// 严格网关 400 拒绝 stream_options：去掉该字段重试一次并成功。
func TestDiagnoseOpenAIStream_RetriesWithoutStreamOptionsOn400(t *testing.T) {
	var calls int32
	var firstHasOpts, secondHasOpts bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, has := body["stream_options"]
		if atomic.AddInt32(&calls, 1) == 1 {
			firstHasOpts = has
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, streamOptionsRejectBody)
			return
		}
		secondHasOpts = has
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":13,\"completion_tokens\":4}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	var got string
	if err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		got += token
		return nil
	}); err != nil {
		t.Fatalf("降级重试后应成功: %v", err)
	}

	if calls != 2 {
		t.Fatalf("应恰好请求 2 次（首次 + 降级重试），got %d", calls)
	}
	if !firstHasOpts {
		t.Fatal("首次请求应带 stream_options")
	}
	if secondHasOpts {
		t.Fatal("降级重试请求不得带 stream_options")
	}
	if got != "hi" {
		t.Fatalf("流内容必须原样回调，got %q", got)
	}
	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 13 || gotOut-baseOut != 4 {
		t.Fatalf("token 应 +13/+4，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// 普通 400（正文与 stream_options 无关）不得重试。
func TestDiagnoseOpenAIStream_NoRetryOnUnrelated400(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(string) error { return nil }); err == nil {
		t.Fatal("应返回错误")
	}
	if calls != 1 {
		t.Fatalf("普通 400 不得重试，got 请求数 %d", calls)
	}
}

// 非 400 状态码不得重试。
func TestDiagnoseOpenAIStream_NoRetryOnNon400(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, streamOptionsRejectBody)
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(string) error { return nil }); err == nil {
		t.Fatal("应返回错误")
	}
	if calls != 1 {
		t.Fatalf("非 400 不得重试，got 请求数 %d", calls)
	}
}

// 带工具的流式入口：同样做 stream_options 降级重试。
func TestDiagnoseChatWithToolsStream_RetriesWithoutStreamOptionsOn400(t *testing.T) {
	var calls int32
	var firstHasOpts, secondHasOpts bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, has := body["stream_options"]
		if atomic.AddInt32(&calls, 1) == 1 {
			firstHasOpts = has
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, streamOptionsRejectBody)
			return
		}
		secondHasOpts = has
		if body["stream"] != true {
			t.Errorf("重试请求仍须是流式，got %v", body["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":52,\"completion_tokens\":8}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	var content string
	resp, err := provider.DiagnoseChatWithToolsStream(context.Background(),
		[]ChatMessage{{Role: "user", Content: "hi"}}, nil,
		StreamCallback{OnToken: func(token string) { content += token }})
	if err != nil {
		t.Fatalf("降级重试后应成功: %v", err)
	}

	if calls != 2 {
		t.Fatalf("应恰好请求 2 次，got %d", calls)
	}
	if !firstHasOpts {
		t.Fatal("首次请求应带 stream_options")
	}
	if secondHasOpts {
		t.Fatal("降级重试请求不得带 stream_options")
	}
	if content != "hi" || resp.Content != "hi" {
		t.Fatalf("流内容必须保留，callback=%q resp=%q", content, resp.Content)
	}
	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 52 || gotOut-baseOut != 8 {
		t.Fatalf("token 应 +52/+8，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// 带工具的流式入口：普通 400 不重试。
func TestDiagnoseChatWithToolsStream_NoRetryOnUnrelated400(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"model not found"}}`)
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.DiagnoseChatWithToolsStream(context.Background(),
		[]ChatMessage{{Role: "user", Content: "hi"}}, nil, StreamCallback{}); err == nil {
		t.Fatal("应返回错误")
	}
	if calls != 1 {
		t.Fatalf("普通 400 不得重试，got 请求数 %d", calls)
	}
}

// 带工具的流式入口：非 400 不重试。
func TestDiagnoseChatWithToolsStream_NoRetryOnNon400(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, streamOptionsRejectBody)
	}))
	defer server.Close()

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.DiagnoseChatWithToolsStream(context.Background(),
		[]ChatMessage{{Role: "user", Content: "hi"}}, nil, StreamCallback{}); err == nil {
		t.Fatal("应返回错误")
	}
	if calls != 1 {
		t.Fatalf("非 400 不得重试，got 请求数 %d", calls)
	}
}

// 统一口径：usage chunk 已到达后 callback 报错，仍要记真实 token。
func TestDiagnoseOpenAIStream_CallbackErrorAfterUsageRecordsTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":19,\"completion_tokens\":7}}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		if token == "b" {
			return errors.New("downstream write failed")
		}
		return nil
	})
	if err == nil {
		t.Fatal("callback 报错必须向上返回")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 19 || gotOut-baseOut != 7 {
		t.Fatalf("已解析的真实 usage 必须记录（+19/+7），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// 带工具的流式入口：usage chunk 之后 SSE 扫描出错，仍要记真实 token。
func TestDiagnoseChatWithToolsStream_ScannerErrorAfterUsageRecordsTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":23,\"completion_tokens\":5}}\n\n")
		// 超过 bufio.Scanner 默认 64KB 行上限，触发扫描错误
		_, _ = io.WriteString(w, "data: "+strings.Repeat("x", 70*1024)+"\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	if _, err := provider.DiagnoseChatWithToolsStream(context.Background(),
		[]ChatMessage{{Role: "user", Content: "hi"}}, nil, StreamCallback{}); err == nil {
		t.Fatal("扫描错误必须向上返回")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 23 || gotOut-baseOut != 5 {
		t.Fatalf("已解析的真实 usage 必须记录（+23/+5），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// Anthropic 流式：message_delta 已给 usage 后 callback 报错，仍要记真实 token。
func TestDiagnoseAnthropicStream_CallbackErrorAfterUsageRecordsTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":17,\"output_tokens\":0}}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"he\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"x\"}}\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("anthropic", "claude", "test-key", server.URL, 30)
	err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		if token == "x" {
			return errors.New("downstream write failed")
		}
		return nil
	})
	if err == nil {
		t.Fatal("callback 报错必须向上返回")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 17 || gotOut-baseOut != 9 {
		t.Fatalf("已解析的真实 usage 必须记录（+17/+9），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// 流式出错且全程无 usage：不得记任何 token。
func TestDiagnoseOpenAIStream_ErrorWithoutUsageNoTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n")
	}))
	defer server.Close()

	baseIn, baseOut := tokenCounters(t)

	provider := NewHTTPLLMProvider("openai", "gpt-4", "test-key", server.URL, 30)
	err := provider.DiagnoseStream(context.Background(), interfaces.DiagnosisPrompt{}, nil, func(token string) error {
		if token == "b" {
			return errors.New("downstream write failed")
		}
		return nil
	})
	if err == nil {
		t.Fatal("callback 报错必须向上返回")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("无 usage 不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

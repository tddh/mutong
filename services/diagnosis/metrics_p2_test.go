package diagnosis

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// gatherFamily 从默认注册表采集指定指标族；未注册则直接失败。
func gatherFamily(t *testing.T, name string) *dto.MetricFamily {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("gather 失败: %v", err)
	}
	for _, f := range families {
		if f.GetName() == name {
			return f
		}
	}
	t.Fatalf("指标 %s 未注册", name)
	return nil
}

// findMetric 在指标族中按标签定位序列。
func findMetric(family *dto.MetricFamily, labels map[string]string) *dto.Metric {
	for _, m := range family.GetMetric() {
		ok := true
		for k, v := range labels {
			found := false
			for _, lp := range m.GetLabel() {
				if lp.GetName() == k && lp.GetValue() == v {
					found = true
					break
				}
			}
			if !found {
				ok = false
				break
			}
		}
		if ok {
			return m
		}
	}
	return nil
}

// hasLabelValue 判断指标族中是否存在任意序列带该标签值（用于高基数断言）。
func hasLabelValue(family *dto.MetricFamily, label, value string) bool {
	for _, m := range family.GetMetric() {
		for _, lp := range m.GetLabel() {
			if lp.GetName() == label && lp.GetValue() == value {
				return true
			}
		}
	}
	return false
}

func counterValue(t *testing.T, family string, labels map[string]string) float64 {
	t.Helper()
	m := findMetric(gatherFamily(t, family), labels)
	if m == nil || m.Counter == nil {
		t.Fatalf("%s%v 序列不存在", family, labels)
	}
	return m.Counter.GetValue()
}

func histSampleCount(t *testing.T, family string, labels map[string]string) uint64 {
	t.Helper()
	m := findMetric(gatherFamily(t, family), labels)
	if m == nil || m.Histogram == nil {
		t.Fatalf("%s%v 序列不存在", family, labels)
	}
	return m.Histogram.GetSampleCount()
}

func histSampleSum(t *testing.T, family string, labels map[string]string) float64 {
	t.Helper()
	m := findMetric(gatherFamily(t, family), labels)
	if m == nil || m.Histogram == nil {
		t.Fatalf("%s%v 序列不存在", family, labels)
	}
	return m.Histogram.GetSampleSum()
}

// P2 指标必须全部注册；llm_tokens_total 与 llm_calls_total 启动即预创建零值序列。
func TestP2MetricsRegisteredWithZeroSeries(t *testing.T) {
	for _, name := range []string{
		"llm_tokens_total",
		"llm_calls_total",
		"llm_call_duration_seconds",
		"agent_iterations",
		"tool_calls_total",
		"tool_call_duration_seconds",
	} {
		gatherFamily(t, name)
	}

	tokens := gatherFamily(t, "llm_tokens_total")
	for _, tt := range []string{"input", "output"} {
		m := findMetric(tokens, map[string]string{"token_type": tt})
		if m == nil {
			t.Fatalf("llm_tokens_total{token_type=%q} 必须启动预创建", tt)
		}
	}
	if got := len(tokens.GetMetric()); got != 2 {
		t.Fatalf("llm_tokens_total 只能有 input/output 两条序列，got %d", got)
	}

	calls := gatherFamily(t, "llm_calls_total")
	for _, source := range []string{LLMSourceChat, LLMSourceDiagnosis, LLMSourcePostmortem, LLMSourceOther} {
		for _, result := range []string{"success", "error"} {
			if m := findMetric(calls, map[string]string{"origin": source, "result": result}); m == nil {
				t.Fatalf("llm_calls_total{origin=%q,result=%q} 必须启动预创建", source, result)
			}
		}
	}
	if got := len(calls.GetMetric()); got != 8 {
		t.Fatalf("llm_calls_total 必须有 8 条零值序列，got %d", got)
	}

	// 两个无标签直方图不得带任何标签维度。
	for _, name := range []string{"llm_call_duration_seconds", "agent_iterations"} {
		f := gatherFamily(t, name)
		if got := len(f.GetMetric()); got != 1 {
			t.Fatalf("%s 必须是无标签单序列，got %d", name, got)
		}
		if len(f.GetMetric()[0].GetLabel()) != 0 {
			t.Fatalf("%s 不得带标签", name)
		}
	}
}

// token 计数按 input/output 分别累加真实用量。
func TestRecordLLMTokens(t *testing.T) {
	baseIn := counterValue(t, "llm_tokens_total", map[string]string{"token_type": "input"})
	baseOut := counterValue(t, "llm_tokens_total", map[string]string{"token_type": "output"})

	RecordLLMTokens(11, 22)

	if got := counterValue(t, "llm_tokens_total", map[string]string{"token_type": "input"}) - baseIn; got != 11 {
		t.Fatalf("input token 应 +11，got %v", got)
	}
	if got := counterValue(t, "llm_tokens_total", map[string]string{"token_type": "output"}) - baseOut; got != 22 {
		t.Fatalf("output token 应 +22，got %v", got)
	}
}

// 每次模型调用（含失败）记一次耗时。
func TestRecordLLMCallDuration(t *testing.T) {
	base := histSampleCount(t, "llm_call_duration_seconds", nil)

	RecordLLMCallDuration(1500 * time.Millisecond)

	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - base; got != 1 {
		t.Fatalf("llm_call_duration_seconds SampleCount 应 +1，got %v", got)
	}
}

// 一次 Agent 运行 Observe 一次迭代数。
func TestRecordAgentIterations(t *testing.T) {
	base := histSampleCount(t, "agent_iterations", nil)
	baseSum := histSampleSum(t, "agent_iterations", nil)

	RecordAgentIterations(3)

	if got := histSampleCount(t, "agent_iterations", nil) - base; got != 1 {
		t.Fatalf("agent_iterations SampleCount 应 +1，got %v", got)
	}
	if got := histSampleSum(t, "agent_iterations", nil) - baseSum; got != 3 {
		t.Fatalf("agent_iterations SampleSum 应 +3，got %v", got)
	}
}

// 已注册工具名按 success/error 记次数与耗时。
func TestRecordToolCall_RegisteredTool(t *testing.T) {
	RegisterToolMetrics("p2_registered_tool")

	baseOK := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_registered_tool", "result": "success"})
	baseErr := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_registered_tool", "result": "error"})
	baseDur := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_registered_tool"})

	RecordToolCall("p2_registered_tool", true, 20*time.Millisecond)
	RecordToolCall("p2_registered_tool", false, 30*time.Millisecond)

	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_registered_tool", "result": "success"}) - baseOK; got != 1 {
		t.Fatalf("success 应 +1，got %v", got)
	}
	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_registered_tool", "result": "error"}) - baseErr; got != 1 {
		t.Fatalf("error 应 +1，got %v", got)
	}
	if got := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_registered_tool"}) - baseDur; got != 2 {
		t.Fatalf("tool_call_duration_seconds SampleCount 应 +2，got %v", got)
	}
}

// 未注册的工具名必须落到常量 unknown，原始字符串不得进入标签。
func TestRecordToolCall_UnregisteredToolMapsToUnknown(t *testing.T) {
	raw := "attacker-supplied-tool-name-12345"
	baseUnknown := counterValue(t, "tool_calls_total", map[string]string{"tool": "unknown", "result": "error"})

	RecordToolCall(raw, false, time.Millisecond)

	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "unknown", "result": "error"}) - baseUnknown; got != 1 {
		t.Fatalf("未注册工具应记到 tool=unknown，got delta %v", got)
	}
	if hasLabelValue(gatherFamily(t, "tool_calls_total"), "tool", raw) {
		t.Fatalf("原始工具名 %q 不得进入标签", raw)
	}
	if hasLabelValue(gatherFamily(t, "tool_call_duration_seconds"), "tool", raw) {
		t.Fatalf("原始工具名 %q 不得进入耗时标签", raw)
	}
}

// 注册工具名时预创建零值序列：counter 两条 result，直方图只建 child 不 Observe 0。
func TestRegisterToolMetrics_PrecreatesZeroSeries(t *testing.T) {
	RegisterToolMetrics("p2_zero_tool")

	calls := gatherFamily(t, "tool_calls_total")
	for _, result := range []string{"success", "error"} {
		m := findMetric(calls, map[string]string{"tool": "p2_zero_tool", "result": result})
		if m == nil {
			t.Fatalf("tool_calls_total{tool=p2_zero_tool,result=%s} 必须预创建", result)
		}
		if got := m.Counter.GetValue(); got != 0 {
			t.Fatalf("预创建序列必须为 0，got %v", got)
		}
	}

	dur := findMetric(gatherFamily(t, "tool_call_duration_seconds"), map[string]string{"tool": "p2_zero_tool"})
	if dur == nil || dur.Histogram == nil {
		t.Fatal("tool_call_duration_seconds{tool=p2_zero_tool} 必须预创建 child")
	}
	if got := dur.Histogram.GetSampleCount(); got != 0 {
		t.Fatalf("预创建直方图不得 Observe 0，SampleCount 应为 0，got %d", got)
	}
}

// scriptedChatModel 按调用次序返回预设响应（Generate 与 Stream 共用同一序列）。
type scriptedChatModel struct {
	mu        sync.Mutex
	responses []*schema.Message
	calls     int
}

func (m *scriptedChatModel) next() *schema.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.calls
	m.calls++
	if idx >= len(m.responses) {
		return &schema.Message{Role: schema.Assistant, Content: "done"}
	}
	return m.responses[idx]
}

func (m *scriptedChatModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func (m *scriptedChatModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	return m.next(), nil
}

func (m *scriptedChatModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return schema.StreamReaderFromArray([]*schema.Message{m.next()}), nil
}

// stubAgentTool 供 Agent 调用的最小工具。
type stubAgentTool struct{ name string }

func (s *stubAgentTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name:        s.name,
		Desc:        "stub",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}, nil
}

func (s *stubAgentTool) InvokableRun(ctx context.Context, argsInJSON string, opts ...tool.Option) (string, error) {
	return "tool-result", nil
}

// 一次 Agent 运行内的模型调用轮数（含重试）Observe 一次：两轮模型调用 → 一次观测、值 2。
func TestAgentIterations_ObservedOncePerRun(t *testing.T) {
	base := histSampleCount(t, "agent_iterations", nil)
	baseSum := histSampleSum(t, "agent_iterations", nil)

	scripted := &scriptedChatModel{responses: []*schema.Message{
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:       "call-1",
				Function: schema.FunctionCall{Name: "p2_stub_agent_tool", Arguments: "{}"},
			}},
			ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls"},
		},
		{Role: schema.Assistant, Content: "final answer"},
	}}
	agent := NewDiagnosisAgent(scripted, []tool.InvokableTool{&stubAgentTool{name: "p2_stub_agent_tool"}}, &mockDiagLogger{})

	err := agent.RunStreamWithMessages(context.Background(), []*schema.Message{schema.UserMessage("hi")}, "sys",
		func(chunk string, toolCall *ToolCallInfo) error { return nil })
	if err != nil {
		t.Fatalf("Agent 运行失败: %v", err)
	}

	if got := scripted.callCount(); got != 2 {
		t.Fatalf("脚本模型应被调用 2 轮，got %d", got)
	}
	if got := histSampleCount(t, "agent_iterations", nil) - base; got != 1 {
		t.Fatalf("一次运行只 Observe 一次，got delta %v", got)
	}
	if got := histSampleSum(t, "agent_iterations", nil) - baseSum; got != 2 {
		t.Fatalf("agent_iterations 应为 2 轮，got %v", got)
	}
}

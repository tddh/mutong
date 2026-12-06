package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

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

func counterValue(t *testing.T, labels map[string]string) float64 {
	t.Helper()
	m := findMetric(gatherFamily(t, "tool_calls_total"), labels)
	if m == nil || m.Counter == nil {
		t.Fatalf("tool_calls_total%v 序列不存在", labels)
	}
	return m.Counter.GetValue()
}

func histCount(t *testing.T, tool string) uint64 {
	t.Helper()
	m := findMetric(gatherFamily(t, "tool_call_duration_seconds"), map[string]string{"tool": tool})
	if m == nil || m.Histogram == nil {
		t.Fatalf("tool_call_duration_seconds{tool=%s} 序列不存在", tool)
	}
	return m.Histogram.GetSampleCount()
}

func newMetricsServer(t *testing.T, tools map[string]ToolHandler) *Server {
	t.Helper()
	s := &Server{logger: ownershipTestLogger{}, tools: tools}
	s.registerToolMetrics()
	return s
}

// 成功工具调用：记 result=success 与耗时。
func TestExecuteTool_RecordsSuccessAndDuration(t *testing.T) {
	s := newMetricsServer(t, map[string]ToolHandler{
		"p2_mcp_tool": func(ctx context.Context, args map[string]string) (string, error) {
			return "ok", nil
		},
	})

	baseOK := counterValue(t, map[string]string{"tool": "p2_mcp_tool", "result": "success"})
	baseErr := counterValue(t, map[string]string{"tool": "p2_mcp_tool", "result": "error"})
	baseDur := histCount(t, "p2_mcp_tool")

	out, err := s.ExecuteTool(context.Background(), "p2_mcp_tool", map[string]string{"a": "b"})
	if err != nil {
		t.Fatalf("ExecuteTool 失败: %v", err)
	}
	if out != "ok" {
		t.Fatalf("结果必须原样返回，got %q", out)
	}

	if got := counterValue(t, map[string]string{"tool": "p2_mcp_tool", "result": "success"}) - baseOK; got != 1 {
		t.Fatalf("success 应 +1，got %v", got)
	}
	if got := counterValue(t, map[string]string{"tool": "p2_mcp_tool", "result": "error"}) - baseErr; got != 0 {
		t.Fatalf("error 不得变化，got %v", got)
	}
	if got := histCount(t, "p2_mcp_tool") - baseDur; got != 1 {
		t.Fatalf("耗时 SampleCount 应 +1，got %v", got)
	}
}

// 工具执行失败：记 result=error 与耗时。
func TestExecuteTool_RecordsError(t *testing.T) {
	s := newMetricsServer(t, map[string]ToolHandler{
		"p2_mcp_fail_tool": func(ctx context.Context, args map[string]string) (string, error) {
			return "", errors.New("graph unreachable")
		},
	})

	baseOK := counterValue(t, map[string]string{"tool": "p2_mcp_fail_tool", "result": "success"})
	baseErr := counterValue(t, map[string]string{"tool": "p2_mcp_fail_tool", "result": "error"})
	baseDur := histCount(t, "p2_mcp_fail_tool")

	if _, err := s.ExecuteTool(context.Background(), "p2_mcp_fail_tool", nil); err == nil {
		t.Fatal("工具失败必须返回错误")
	}

	if got := counterValue(t, map[string]string{"tool": "p2_mcp_fail_tool", "result": "error"}) - baseErr; got != 1 {
		t.Fatalf("error 应 +1，got %v", got)
	}
	if got := counterValue(t, map[string]string{"tool": "p2_mcp_fail_tool", "result": "success"}) - baseOK; got != 0 {
		t.Fatalf("success 不得变化，got %v", got)
	}
	if got := histCount(t, "p2_mcp_fail_tool") - baseDur; got != 1 {
		t.Fatalf("失败调用也应记耗时，got %v", got)
	}
}

// 未注册工具名（可来自 LLM/HTTP 调用方）必须落到常量 unknown，原始字符串不得进标签。
func TestExecuteTool_UnknownToolUsesConstantLabel(t *testing.T) {
	s := newMetricsServer(t, map[string]ToolHandler{
		"p2_mcp_tool": func(ctx context.Context, args map[string]string) (string, error) { return "ok", nil },
	})
	raw := "p2_attacker_tool_name"

	baseUnknown := counterValue(t, map[string]string{"tool": "unknown", "result": "error"})

	if _, err := s.ExecuteTool(context.Background(), raw, nil); err == nil {
		t.Fatal("未知工具必须返回错误")
	}

	if got := counterValue(t, map[string]string{"tool": "unknown", "result": "error"}) - baseUnknown; got != 1 {
		t.Fatalf("未知工具应记到 tool=unknown，got delta %v", got)
	}
	if hasLabelValue(gatherFamily(t, "tool_calls_total"), "tool", raw) {
		t.Fatalf("原始工具名 %q 不得进入标签", raw)
	}
	if hasLabelValue(gatherFamily(t, "tool_call_duration_seconds"), "tool", raw) {
		t.Fatalf("原始工具名 %q 不得进入耗时标签", raw)
	}
}

// 注册工具名时预创建零值序列（counter 两条 result + 直方图 child，不 Observe 0）。
func TestRegisterToolMetrics_PrecreatesZeroSeries(t *testing.T) {
	newMetricsServer(t, map[string]ToolHandler{
		"p2_mcp_zero_tool": func(ctx context.Context, args map[string]string) (string, error) { return "", nil },
	})

	calls := gatherFamily(t, "tool_calls_total")
	for _, result := range []string{"success", "error"} {
		m := findMetric(calls, map[string]string{"tool": "p2_mcp_zero_tool", "result": result})
		if m == nil {
			t.Fatalf("tool_calls_total{tool=p2_mcp_zero_tool,result=%s} 必须预创建", result)
		}
		if got := m.Counter.GetValue(); got != 0 {
			t.Fatalf("预创建序列必须为 0，got %v", got)
		}
	}
	dur := findMetric(gatherFamily(t, "tool_call_duration_seconds"), map[string]string{"tool": "p2_mcp_zero_tool"})
	if dur == nil || dur.Histogram == nil {
		t.Fatal("tool_call_duration_seconds{tool=p2_mcp_zero_tool} 必须预创建 child")
	}
	if got := dur.Histogram.GetSampleCount(); got != 0 {
		t.Fatalf("预创建直方图不得 Observe 0，got %d", got)
	}
}

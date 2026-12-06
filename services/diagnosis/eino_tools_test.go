package diagnosis

import (
	"context"
	"errors"
	"testing"
)

// Eino 工具适配器：成功调用记 result=success 与耗时。
func TestMCPToolAdapter_RecordsSuccessAndDuration(t *testing.T) {
	tools := ConvertToEinoTools(map[string]ToolDefAndHandler{
		"p2_eino_tool": {
			Description: "测试工具",
			Handler: func(ctx context.Context, args map[string]string) (string, error) {
				return "ok", nil
			},
		},
	}, &mockDiagLogger{})
	if len(tools) != 1 {
		t.Fatalf("应转换出 1 个工具，got %d", len(tools))
	}

	baseOK := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_tool", "result": "success"})
	baseErr := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_tool", "result": "error"})
	baseDur := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_eino_tool"})

	out, err := tools[0].InvokableRun(context.Background(), `{"namespace":"default"}`)
	if err != nil {
		t.Fatalf("InvokableRun 失败: %v", err)
	}
	if out != "ok" {
		t.Fatalf("结果必须原样返回，got %q", out)
	}

	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_tool", "result": "success"}) - baseOK; got != 1 {
		t.Fatalf("success 应 +1，got %v", got)
	}
	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_tool", "result": "error"}) - baseErr; got != 0 {
		t.Fatalf("error 不得变化，got %v", got)
	}
	if got := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_eino_tool"}) - baseDur; got != 1 {
		t.Fatalf("耗时 SampleCount 应 +1，got %v", got)
	}
}

// 工具执行失败：记 result=error（Agent 层的 safeToolHandler 会吞掉错误，指标必须在此之前记真实结果）。
func TestMCPToolAdapter_RecordsError(t *testing.T) {
	tools := ConvertToEinoTools(map[string]ToolDefAndHandler{
		"p2_eino_fail_tool": {
			Description: "失败工具",
			Handler: func(ctx context.Context, args map[string]string) (string, error) {
				return "", errors.New("k8s api unreachable")
			},
		},
	}, &mockDiagLogger{})

	baseOK := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_fail_tool", "result": "success"})
	baseErr := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_fail_tool", "result": "error"})
	baseDur := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_eino_fail_tool"})

	if _, err := tools[0].InvokableRun(context.Background(), `{}`); err == nil {
		t.Fatal("工具失败必须返回错误")
	}

	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_fail_tool", "result": "error"}) - baseErr; got != 1 {
		t.Fatalf("error 应 +1，got %v", got)
	}
	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "p2_eino_fail_tool", "result": "success"}) - baseOK; got != 0 {
		t.Fatalf("success 不得变化，got %v", got)
	}
	if got := histSampleCount(t, "tool_call_duration_seconds", map[string]string{"tool": "p2_eino_fail_tool"}) - baseDur; got != 1 {
		t.Fatalf("失败调用也应记耗时，got %v", got)
	}
}

// 未经注册的工具名（绕过 ConvertToEinoTools 直接构造）必须落到 unknown，原始名不得进标签。
func TestMCPToolAdapter_UnregisteredNameMapsToUnknown(t *testing.T) {
	raw := "p2_unregistered_tool_name"
	adapter := &MCPToolAdapter{
		name:        raw,
		description: "未注册",
		handler: func(ctx context.Context, args map[string]string) (string, error) {
			return "ok", nil
		},
		logger: &mockDiagLogger{},
	}

	baseUnknown := counterValue(t, "tool_calls_total", map[string]string{"tool": "unknown", "result": "success"})

	if _, err := adapter.InvokableRun(context.Background(), `{}`); err != nil {
		t.Fatalf("InvokableRun 失败: %v", err)
	}

	if got := counterValue(t, "tool_calls_total", map[string]string{"tool": "unknown", "result": "success"}) - baseUnknown; got != 1 {
		t.Fatalf("未注册工具应记到 tool=unknown，got delta %v", got)
	}
	if hasLabelValue(gatherFamily(t, "tool_calls_total"), "tool", raw) {
		t.Fatalf("原始工具名 %q 不得进入标签", raw)
	}
}

// ConvertToEinoTools 必须按实际工具名预创建零值序列。
func TestConvertToEinoTools_PrecreatesToolSeries(t *testing.T) {
	ConvertToEinoTools(map[string]ToolDefAndHandler{
		"p2_eino_zero_tool": {
			Description: "零值工具",
			Handler: func(ctx context.Context, args map[string]string) (string, error) {
				return "", nil
			},
		},
	}, &mockDiagLogger{})

	calls := gatherFamily(t, "tool_calls_total")
	for _, result := range []string{"success", "error"} {
		if m := findMetric(calls, map[string]string{"tool": "p2_eino_zero_tool", "result": result}); m == nil {
			t.Fatalf("tool_calls_total{tool=p2_eino_zero_tool,result=%s} 必须预创建", result)
		}
	}
	dur := findMetric(gatherFamily(t, "tool_call_duration_seconds"), map[string]string{"tool": "p2_eino_zero_tool"})
	if dur == nil || dur.Histogram == nil {
		t.Fatal("tool_call_duration_seconds{tool=p2_eino_zero_tool} 必须预创建 child")
	}
	if got := dur.Histogram.GetSampleCount(); got != 0 {
		t.Fatalf("预创建直方图不得 Observe 0，got %d", got)
	}
}

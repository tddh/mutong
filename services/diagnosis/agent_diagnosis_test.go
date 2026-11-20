package diagnosis

import (
	"context"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/interfaces"
	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_models "gitee.com/tddh/mutong/models/diagnosis"
)

type fakeLLMProvider struct {
	result *interfaces.LLMDiagnosisResult
}

func (f *fakeLLMProvider) Diagnose(ctx context.Context, prompt interfaces.DiagnosisPrompt) (*interfaces.LLMDiagnosisResult, error) {
	return f.result, nil
}

func (f *fakeLLMProvider) GeneratePostmortemInsights(ctx context.Context, prompt interfaces.PostmortemInsightsPrompt) (*interfaces.PostmortemInsightsResult, error) {
	return nil, nil
}

func (f *fakeLLMProvider) GenerateEmbedding(ctx context.Context, text string) ([]float32, error) {
	return nil, nil
}

// LLM 自报 auto_fixable=true 不得成为执行授权（README「LLM 不可越权」的代码强制）
func TestEngineLLMPath_ForcesAutoFixableFalse(t *testing.T) {
	alerts := map[string]*alert_models.ProcessedAlert{
		"fp-llm": makeAlert("fp-llm", "Pod", "mystery-pod", "prod", "SomeUnknownAlert"),
	}
	engine := newTestEngine(alerts)
	engine.WithLLMProvider(&fakeLLMProvider{result: &interfaces.LLMDiagnosisResult{
		RootCause:  "LLM 判定的根因",
		Confidence: 0.9,
		Evidence:   []string{"证据"},
		Remediation: []diagnosis_models.RemediationSuggestion{{
			Action:      "restart_pod",
			Description: "重启",
			RiskLevel:   "low",
			AutoFixable: true, // LLM 越权自报
		}},
	}})

	result, err := engine.Diagnose(context.Background(), diagnosis_models.DiagnosisRequest{Fingerprint: "fp-llm"})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if len(result.Remediations) == 0 {
		t.Fatal("expected LLM remediation in result")
	}
	if result.Remediations[0].AutoFixable {
		t.Fatal("LLM-reported auto_fixable=true must be forced to false")
	}
}

func TestParseLLMResponse_AgentOutputVariants(t *testing.T) {
	body := `{"root_cause":"磁盘满","confidence":0.8,"evidence":["disk 95%"],"remediation":{"action":"restart_pod","description":"d","steps":["s"],"risk_level":"low","auto_fixable":false}}`
	cases := []string{
		body,
		"```json\n" + body + "\n```",
		"调查完成，结论如下：\n" + body,
		body + "\n以上。",
	}
	for i, content := range cases {
		r, err := parseLLMResponse(content)
		if err != nil {
			t.Fatalf("case %d parse error: %v", i, err)
		}
		if r.RootCause != "磁盘满" {
			t.Fatalf("case %d wrong root cause: %s", i, r.RootCause)
		}
	}
	if _, err := parseLLMResponse("完全不是 JSON"); err == nil {
		t.Fatal("non-JSON content must fail")
	}
}

func TestBuildAgentDiagnosisSystemPrompt(t *testing.T) {
	prompt := interfaces.DiagnosisPrompt{
		Alert: map[string]string{"alertname": "PodOOMKilled"},
	}
	agentPrompt := buildAgentDiagnosisSystemPrompt(prompt, nil)
	for _, want := range []string{"search_similar_cases", "get_resource_metrics", "ALERT:", "auto_fixable MUST always be false", "FINAL response"} {
		if !strings.Contains(agentPrompt, want) {
			t.Fatalf("agent prompt missing %q", want)
		}
	}
	oneShot := buildDiagnosisSystemPrompt(prompt, nil)
	if strings.Contains(oneShot, "search_similar_cases") {
		t.Fatal("one-shot prompt must not instruct tool use")
	}
	if !strings.Contains(oneShot, "ALERT:") || !strings.Contains(oneShot, "SINGLE JSON object") {
		t.Fatal("one-shot prompt lost context or JSON contract")
	}
}

func TestAgentConcurrencyGuard(t *testing.T) {
	engine := newTestEngine(nil)
	if !engine.acquireAgentSlot() || !engine.acquireAgentSlot() {
		t.Fatal("two slots should be available")
	}
	if engine.acquireAgentSlot() {
		t.Fatal("third acquire must fail (saturation → one-shot fallback)")
	}
	engine.releaseAgentSlot()
	if !engine.acquireAgentSlot() {
		t.Fatal("slot should be available after release")
	}
	engine.releaseAgentSlot()
	engine.releaseAgentSlot()
}

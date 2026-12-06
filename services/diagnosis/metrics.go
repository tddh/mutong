package diagnosis

import (
	"context"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// LLM 调用来源（封闭枚举，防止标签高基数）。
const (
	LLMSourceChat       = "chat"
	LLMSourceDiagnosis  = "diagnosis"
	LLMSourcePostmortem = "postmortem"
	LLMSourceOther      = "other"
)

type llmSourceCtxKey struct{}

// WithLLMSource 给 LLM 调用链打来源标签，供 TokenTrackingChatModel 的统一出口计数。
func WithLLMSource(ctx context.Context, source string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, llmSourceCtxKey{}, normalizeLLMSource(source))
}

func llmSourceFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(llmSourceCtxKey{}).(string); ok {
			return normalizeLLMSource(v)
		}
	}
	return LLMSourceOther
}

func normalizeLLMSource(source string) string {
	switch source {
	case LLMSourceChat, LLMSourceDiagnosis, LLMSourcePostmortem:
		return source
	default:
		return LLMSourceOther
	}
}

var (
	diagnosisTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "diagnosis_total",
			Help: "Total number of diagnoses performed",
		},
		[]string{"path"},
	)

	diagnosisDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "diagnosis_duration_seconds",
			Help:    "Time spent performing a diagnosis",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"path"},
	)

	llmFallbackTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "llm_fallback_total",
			Help: "Total number of LLM fallback attempts",
		},
		[]string{"result"},
	)

	diagnosisConfidence = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "diagnosis_confidence",
			Help:    "Confidence scores of diagnoses",
			Buckets: []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0},
		},
	)

	topologyNodesCount = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "topology_nodes_count",
			Help:    "Number of nodes in topology snapshots",
			Buckets: []float64{1, 5, 10, 20, 50, 100},
		},
	)

	topologyEdgesCount = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "topology_edges_count",
			Help:    "Number of edges in topology snapshots",
			Buckets: []float64{0, 5, 10, 20, 50, 100},
		},
	)

	topologySyncErrorsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "topology_sync_errors_total",
		Help: "Total failed ForceSyncResources rounds (per-round, not per-edge write failures)",
	})

	topologySyncDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "topology_sync_duration_seconds",
		Help:    "Time spent per ForceSyncResources round",
		Buckets: []float64{1, 5, 10, 30, 60, 120, 300},
	})

	// llm_tokens_total 真实模型用量（input=prompt，output=completion）。
	// 只累加响应里真实返回的 usage，usage 缺失时绝不估算。
	llmTokensTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "llm_tokens_total",
			Help: "Total LLM tokens from real usage responses, by token type (input|output)",
		},
		[]string{"token_type"},
	)

	// llm_calls_total 所有 LLM 调用按来源与结果计数（chat/diagnosis/postmortem）。
	llmCallsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "llm_calls_total",
			Help: "Total LLM calls by origin (chat|diagnosis|postmortem|other) and result (success|error)",
		},
		[]string{"origin", "result"},
	)

	// llm_call_duration_seconds 单次模型调用全流耗时（含失败调用）。
	llmCallDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "llm_call_duration_seconds",
		Help:    "Wall time of a single LLM call (whole stream for streaming calls), including failed calls",
		Buckets: []float64{0.5, 1, 2, 5, 10, 20, 30, 60, 90, 120, 180, 300},
	})

	// agent_iterations 一次 Agent 运行内的模型调用轮数（含重试），每次运行 Observe 一次。
	agentIterations = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "agent_iterations",
		Help:    "Model call rounds within one agent run (retries included), observed once per run",
		Buckets: []float64{1, 2, 3, 4, 5, 6, 8, 10, 12, 15, 20},
	})

	// tool_calls_total 工具调用次数；tool 仅取已注册工具名，未注册一律归为 unknown。
	toolCallsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "tool_calls_total",
			Help: "Total MCP tool calls by registered tool name and result (success|error)",
		},
		[]string{"tool", "result"},
	)

	toolCallDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "tool_call_duration_seconds",
			Help:    "Time spent executing an MCP tool call, by registered tool name",
			Buckets: []float64{0.01, 0.05, 0.1, 0.5, 1, 2, 5, 10, 30, 60},
		},
		[]string{"tool"},
	)
)

// P2 标签封闭枚举：token_type、result 取值固定；tool 只允许已注册工具名。
const (
	tokenTypeInput  = "input"
	tokenTypeOutput = "output"

	toolResultSuccess = "success"
	toolResultError   = "error"

	// toolLabelUnknown 未注册工具名的统一兜底标签，防止外部输入打爆基数。
	toolLabelUnknown = "unknown"
)

// ToolLabelUnknown 供其它包在工具名未命中注册表时使用的常量标签。
const ToolLabelUnknown = toolLabelUnknown

var (
	toolRegistryMu  sync.RWMutex
	registeredTools = map[string]struct{}{toolLabelUnknown: {}}
)

func init() {
	prometheus.MustRegister(diagnosisTotal)
	prometheus.MustRegister(diagnosisDuration)
	prometheus.MustRegister(llmFallbackTotal)
	prometheus.MustRegister(diagnosisConfidence)
	prometheus.MustRegister(topologyNodesCount)
	prometheus.MustRegister(topologyEdgesCount)
	prometheus.MustRegister(topologySyncErrorsTotal)
	prometheus.MustRegister(topologySyncDuration)

	prometheus.MustRegister(llmTokensTotal)
	prometheus.MustRegister(llmCallsTotal)
	prometheus.MustRegister(llmCallDuration)
	prometheus.MustRegister(agentIterations)
	prometheus.MustRegister(toolCallsTotal)
	prometheus.MustRegister(toolCallDuration)

	// 启动预创建零值序列：token_type 为封闭枚举；tool 维度先建 unknown 兜底，
	// 真实工具名在 RegisterToolMetrics 注册时补齐。直方图只建 child，不 Observe 0。
	llmTokensTotal.WithLabelValues(tokenTypeInput)
	llmTokensTotal.WithLabelValues(tokenTypeOutput)
	for _, source := range []string{LLMSourceChat, LLMSourceDiagnosis, LLMSourcePostmortem, LLMSourceOther} {
		llmCallsTotal.WithLabelValues(source, "success")
		llmCallsTotal.WithLabelValues(source, "error")
	}
	toolCallsTotal.WithLabelValues(toolLabelUnknown, toolResultSuccess)
	toolCallsTotal.WithLabelValues(toolLabelUnknown, toolResultError)
	toolCallDuration.WithLabelValues(toolLabelUnknown)
}

// RegisterToolMetrics 登记工具名并预创建其零值序列（counter 两条 result + 耗时直方图 child）。
// 只有登记过的名字才会原样进入 tool 标签，其余一律归为 unknown。
func RegisterToolMetrics(names ...string) {
	for _, name := range names {
		if name == "" {
			continue
		}
		toolRegistryMu.Lock()
		registeredTools[name] = struct{}{}
		toolRegistryMu.Unlock()

		toolCallsTotal.WithLabelValues(name, toolResultSuccess)
		toolCallsTotal.WithLabelValues(name, toolResultError)
		toolCallDuration.WithLabelValues(name)
	}
}

// normalizeToolLabel 把任意工具名收敛到已注册名字或常量 unknown。
func normalizeToolLabel(name string) string {
	toolRegistryMu.RLock()
	defer toolRegistryMu.RUnlock()
	if _, ok := registeredTools[name]; ok {
		return name
	}
	return toolLabelUnknown
}

// RecordToolCall 记一次工具调用：次数按 result=success|error，耗时记入按工具名的直方图。
func RecordToolCall(tool string, success bool, d time.Duration) {
	label := normalizeToolLabel(tool)
	result := toolResultError
	if success {
		result = toolResultSuccess
	}
	toolCallsTotal.WithLabelValues(label, result).Inc()
	toolCallDuration.WithLabelValues(label).Observe(d.Seconds())
}

// RecordLLMTokens 累加一次模型调用的真实 token 用量（input=prompt，output=completion）。
// 调用方必须在响应确实带 usage 时调用；缺失 usage 不得估算。
func RecordLLMTokens(inputTokens, outputTokens int) {
	if inputTokens > 0 {
		llmTokensTotal.WithLabelValues(tokenTypeInput).Add(float64(inputTokens))
	}
	if outputTokens > 0 {
		llmTokensTotal.WithLabelValues(tokenTypeOutput).Add(float64(outputTokens))
	}
}

// RecordLLMCall 记一次 LLM 调用结果。source 归一化到封闭枚举，避免任意标签值。
func RecordLLMCall(source string, success bool) {
	result := "success"
	if !success {
		result = "error"
	}
	llmCallsTotal.WithLabelValues(normalizeLLMSource(source), result).Inc()
}

// RecordLLMCallDuration 记一次模型调用耗时（流式调用为全流耗时，含失败调用）。
func RecordLLMCallDuration(d time.Duration) {
	llmCallDuration.Observe(d.Seconds())
}

// RecordAgentIterations 记一次 Agent 运行内的模型调用轮数（含重试）。
func RecordAgentIterations(n int) {
	agentIterations.Observe(float64(n))
}

type DiagnosisMetrics struct{}

func (m *DiagnosisMetrics) RecordDiagnosis(path string, duration time.Duration, confidence float64) {
	diagnosisTotal.WithLabelValues(path).Inc()
	diagnosisDuration.WithLabelValues(path).Observe(duration.Seconds())
	diagnosisConfidence.Observe(confidence)
}

func (m *DiagnosisMetrics) RecordLLMFallback(success bool) {
	result := "success"
	if !success {
		result = "failed"
	}
	llmFallbackTotal.WithLabelValues(result).Inc()
}

func (m *DiagnosisMetrics) RecordTopologySnapshot(nodes, edges int) {
	topologyNodesCount.Observe(float64(nodes))
	topologyEdgesCount.Observe(float64(edges))
}

// RecordChatCompletion 记一次界面 AI 对话完成（含错误完成），供 controllers 调用。
// 只记 diagnosis_total{path="chat"} 与 diagnosis_duration_seconds{path="chat"}；
// 对话无置信度输出，不记 diagnosis_confidence（传 0 会污染置信度直方图）。
func RecordChatCompletion(duration time.Duration) {
	diagnosisTotal.WithLabelValues("chat").Inc()
	diagnosisDuration.WithLabelValues("chat").Observe(duration.Seconds())
}

// RecordTopologySyncError 计一轮 ForceSyncResources 失败（包级函数，供 services 包调用）。
func RecordTopologySyncError() {
	topologySyncErrorsTotal.Inc()
}

// RecordTopologySyncDuration 记一轮 ForceSyncResources 耗时（含失败轮次）。
func RecordTopologySyncDuration(d time.Duration) {
	topologySyncDuration.Observe(d.Seconds())
}

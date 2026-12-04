package diagnosis

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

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

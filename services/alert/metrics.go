package alert

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	alertsReceivedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "alerts_received_total",
			Help: "Total number of alerts received",
		},
		[]string{"status"},
	)

	alertsSuppressedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "alerts_suppressed_total",
			Help: "Total number of alerts suppressed",
		},
		[]string{"reason"},
	)

	alertsNotifiedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "alerts_notified_total",
			Help: "Total number of alerts notified",
		},
		[]string{"channel"},
	)

	alertsActive = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "alerts_active",
			Help: "Current number of active alerts",
		},
		[]string{"status"},
	)

	alertProcessingDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "alert_processing_duration_seconds",
			Help:    "Time spent processing an alert",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"suppressed"},
	)

	TopologyCacheHits   = prometheus.NewCounter(prometheus.CounterOpts{Name: "topology_cache_hits_total", Help: "Total topology cache hits"})
	TopologyCacheMisses = prometheus.NewCounter(prometheus.CounterOpts{Name: "topology_cache_misses_total", Help: "Total topology cache misses"})

	alertEnrichDegradedTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "alert_enrichment_degraded_total",
		Help: "Total alerts enriched with fallback due to NebulaGraph timeout/error",
	})

	alertProcessingLatency = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "alert_batch_processing_latency_seconds",
		Help:    "Total time to process a batch of alerts",
		Buckets: []float64{0.1, 0.5, 1, 2, 5, 10, 30, 60, 120, 300},
	})

	alertsProcessedTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "alerts_processed_total",
		Help: "Total alerts that completed processing (including degraded-but-continued); received minus processed reflects panic drops",
	})

	alertsProcessErrorsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "alerts_process_errors_total",
			Help: "Alert processing stage failures that continued with fallback (not aborts)",
		},
		[]string{"stage"},
	)

	webhookInvalidTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "webhook_invalid_total",
			Help: "Rejected alert intake requests by reason",
		},
		[]string{"reason"},
	)

	webhookInFlight = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "alert_webhook_in_flight",
		Help: "Alert webhook batches currently being processed; sustained >0 means handlers stuck",
	})

	webhookDeadlineTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "alert_webhook_deadline_exceeded_total",
		Help: "Webhook batches that hit the process deadline and returned partial results",
	})
)

func init() {
	prometheus.MustRegister(alertsReceivedTotal)
	prometheus.MustRegister(alertsSuppressedTotal)
	prometheus.MustRegister(alertsNotifiedTotal)
	prometheus.MustRegister(alertsActive)
	prometheus.MustRegister(alertProcessingDuration)
	prometheus.MustRegister(TopologyCacheHits)
	prometheus.MustRegister(TopologyCacheMisses)
	prometheus.MustRegister(alertEnrichDegradedTotal)
	prometheus.MustRegister(alertProcessingLatency)
	prometheus.MustRegister(alertsProcessedTotal)
	prometheus.MustRegister(alertsProcessErrorsTotal)
	prometheus.MustRegister(webhookInvalidTotal)
	prometheus.MustRegister(webhookInFlight)
	prometheus.MustRegister(webhookDeadlineTotal)
	// CounterVec 惰性创建 series：启动即预创建全部封闭枚举的零值序列，
	// 重启后无事件期间 /metrics 显示 0 而非缺 series（面板 No data）。
	for _, stage := range processErrorStages {
		alertsProcessErrorsTotal.WithLabelValues(stage).Add(0)
	}
	for _, reason := range webhookInvalidReasons {
		webhookInvalidTotal.WithLabelValues(reason).Add(0)
	}
}

type AlertMetrics struct {
	receivedTotal   atomic.Int64
	suppressedTotal atomic.Int64
	notifiedTotal   atomic.Int64
	activeFiring    atomic.Int64
	activeResolved  atomic.Int64
}

func (m *AlertMetrics) GetReceivedTotal() int64   { return m.receivedTotal.Load() }
func (m *AlertMetrics) GetSuppressedTotal() int64 { return m.suppressedTotal.Load() }
func (m *AlertMetrics) GetNotifiedTotal() int64   { return m.notifiedTotal.Load() }
func (m *AlertMetrics) GetActiveFiring() int64    { return m.activeFiring.Load() }
func (m *AlertMetrics) GetActiveResolved() int64  { return m.activeResolved.Load() }

func (m *AlertMetrics) RecordReceived(status string, count int64) {
	if count <= 0 {
		return
	}
	m.receivedTotal.Add(count)
	alertsReceivedTotal.WithLabelValues(status).Add(float64(count))
}

func (m *AlertMetrics) RecordSuppressed(reason string) {
	m.suppressedTotal.Add(1)
	alertsSuppressedTotal.WithLabelValues(reason).Inc()
}

func (m *AlertMetrics) RecordNotified(channel string) {
	m.notifiedTotal.Add(1)
	alertsNotifiedTotal.WithLabelValues(channel).Inc()
}

func (m *AlertMetrics) SetActiveFiring(count int64) {
	m.activeFiring.Store(count)
	alertsActive.WithLabelValues("firing").Set(float64(count))
}

func (m *AlertMetrics) SetActiveResolved(count int64) {
	m.activeResolved.Store(count)
	alertsActive.WithLabelValues("resolved").Set(float64(count))
}

func (m *AlertMetrics) RecordProcessingDuration(start time.Time, suppressed bool) {
	duration := time.Since(start).Seconds()
	alertProcessingDuration.WithLabelValues(fmt.Sprintf("%t", suppressed)).Observe(duration)
}

func (m *AlertMetrics) RecordEnrichmentDegraded(fingerprint string) {
	alertEnrichDegradedTotal.Inc()
}

func (m *AlertMetrics) RecordProcessingLatency(d time.Duration) {
	alertProcessingLatency.Observe(d.Seconds())
}

// RecordProcessed 计一条走完处理流程的告警（含降级继续）。
func (m *AlertMetrics) RecordProcessed() {
	alertsProcessedTotal.Inc()
}

// RecordProcessError 计一次阶段失败（降级继续，非中断）；stage 取 processErrorStages 枚举。
func (m *AlertMetrics) RecordProcessError(stage string) {
	alertsProcessErrorsTotal.WithLabelValues(stage).Inc()
}

// processErrorStages 处理失败阶段的封闭枚举（降级继续，非中断）。
var processErrorStages = []string{"enrich", "suppress", "route", "save", "notify", "panic"}

// webhookInvalidReasons 告警入口拒绝原因的封闭枚举。
var webhookInvalidReasons = []string{"untrusted_ip", "bad_signature", "replay", "body_too_large", "bad_payload", "external_unauthorized"}

// RecordWebhookInvalid 供 controllers 拒绝分支调用（包级函数，避免第二套注册点）。
func RecordWebhookInvalid(reason string) {
	webhookInvalidTotal.WithLabelValues(reason).Inc()
}

// WebhookInvalidCounter 返回指定 reason 的计数器（供测试断言；reason 取封闭枚举）。
func WebhookInvalidCounter(reason string) prometheus.Counter {
	return webhookInvalidTotal.WithLabelValues(reason)
}

package diagnosis

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

// T1：chat 完成只记 total{path="chat"} 与 duration{path="chat"}，不污染置信度直方图。
// 直方图断言用 CollectAndCount（ToFloat64 不支持 histogram）。
func TestRecordChatCompletion_NoConfidencePollution(t *testing.T) {
	baseTotal := testutil.ToFloat64(diagnosisTotal.WithLabelValues("chat"))
	baseDurSamples := testutil.CollectAndCount(diagnosisDuration, "diagnosis_duration_seconds")
	baseConfSamples := testutil.CollectAndCount(diagnosisConfidence, "diagnosis_confidence")

	RecordChatCompletion(1500 * time.Millisecond)

	if got := testutil.ToFloat64(diagnosisTotal.WithLabelValues("chat")) - baseTotal; got != 1 {
		t.Fatalf("diagnosis_total{path=chat} 应 +1，got %v", got)
	}
	if got := testutil.CollectAndCount(diagnosisDuration, "diagnosis_duration_seconds") - baseDurSamples; got != 1 {
		t.Fatalf("chat 首次完成应新增 duration{path=chat} 序列，got delta %v", got)
	}
	if got := testutil.CollectAndCount(diagnosisConfidence, "diagnosis_confidence") - baseConfSamples; got != 0 {
		t.Fatalf("chat 无置信度，diagnosis_confidence 样本数不得变化，got delta %v", got)
	}
}

// T4：同步失败计 errors、每轮（含失败）计 duration。
func TestRecordTopologySyncMetrics(t *testing.T) {
	baseErr := testutil.ToFloat64(topologySyncErrorsTotal)
	baseCount := histogramSampleCount(t, topologySyncDuration)

	RecordTopologySyncError()
	RecordTopologySyncDuration(3 * time.Second)

	if got := testutil.ToFloat64(topologySyncErrorsTotal) - baseErr; got != 1 {
		t.Fatalf("topology_sync_errors_total 应 +1，got %v", got)
	}
	if got := histogramSampleCount(t, topologySyncDuration) - baseCount; got != 1 {
		t.Fatalf("duration SampleCount 应 +1，got delta %v", got)
	}
}

// histogramSampleCount 采集直方图的 SampleCount（观测次数，非 series 数）。
func histogramSampleCount(t *testing.T, h prometheus.Histogram) uint64 {
	t.Helper()
	ch := make(chan prometheus.Metric, 64)
	h.Collect(ch)
	close(ch)
	for m := range ch {
		var pb dto.Metric
		if err := m.Write(&pb); err != nil {
			t.Fatal(err)
		}
		if pb.Histogram != nil && pb.Histogram.SampleCount != nil {
			return *pb.Histogram.SampleCount
		}
	}
	t.Fatal("未采集到直方图样本")
	return 0
}

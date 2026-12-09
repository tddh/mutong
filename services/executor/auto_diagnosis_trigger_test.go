package executor

import (
	"testing"

	diagnosisPkg "gitee.com/tddh/mutong/models/diagnosis"
)

// F7：证据贫瘠但置信度恰 0.8 的快照也必须触发深度排查（nats 案例）。
func TestNeedsDeepDiagnosisPoorEvidenceHighConfidence(t *testing.T) {
	res := &diagnosisPkg.DiagnosisResult{
		RootCauses: []diagnosisPkg.RootCause{{
			Confidence: 0.8,
			Evidence:   []string{"Pod 处于 CrashLoopBackOff"},
		}},
	}
	if !needsDeepDiagnosis(res) {
		t.Fatal("证据贫瘠 + 置信度 0.8 必须触发深度排查")
	}
}

// 有实质证据且置信度足够时不触发（控制 LLM 开销）。
func TestNeedsDeepDiagnosisRichEvidenceSkips(t *testing.T) {
	cases := []*diagnosisPkg.DiagnosisResult{
		{
			RootCauses: []diagnosisPkg.RootCause{{Confidence: 0.9, Evidence: []string{"状态描述"}}},
			RecentLogs: []diagnosisPkg.LogEntry{{Message: "no quorum"}},
		},
		{
			RootCauses: []diagnosisPkg.RootCause{{Confidence: 0.85}},
			Metrics:    []diagnosisPkg.MetricEntry{{MetricName: "restarts", Value: 12}},
		},
		{
			RootCauses:       []diagnosisPkg.RootCause{{Confidence: 0.9}},
			TopologySnapshot: &diagnosisPkg.TopologySnapshot{EventHistory: "BackOff x5"},
		},
		{
			RootCauses: []diagnosisPkg.RootCause{{Confidence: 0.9, Evidence: []string{"StatefulSet nats: 1/3 副本健康"}}},
		},
	}
	for i, res := range cases {
		if needsDeepDiagnosis(res) {
			t.Errorf("case %d: 证据充分且置信度足够不应触发", i)
		}
	}
}

// 置信度低即使证据丰富也要触发（原有行为保留）。
func TestNeedsDeepDiagnosisLowConfidence(t *testing.T) {
	res := &diagnosisPkg.DiagnosisResult{
		RootCauses: []diagnosisPkg.RootCause{{Confidence: 0.5}},
		RecentLogs: []diagnosisPkg.LogEntry{{Message: "x"}},
	}
	if !needsDeepDiagnosis(res) {
		t.Fatal("置信度 < 0.8 必须触发")
	}
}

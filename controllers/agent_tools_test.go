package controllers

import (
	"testing"

	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
)

// run_diagnosis 会递归触发引擎诊断（Agent → Diagnose → Agent），必须从自动诊断工具快照剔除
func TestAgentSafeToolSnapshot(t *testing.T) {
	all := map[string]diagnosis_svc.ToolDefAndHandler{
		"run_diagnosis":        {Description: "recursive"},
		"get_resource_metrics": {Description: "metrics"},
		"search_similar_cases": {Description: "cases"},
	}
	got := agentSafeToolSnapshot(all)
	if _, ok := got["run_diagnosis"]; ok {
		t.Fatal("run_diagnosis must be excluded from engine agent tools")
	}
	if len(got) != 2 {
		t.Fatalf("read-only tools must be preserved, got %d", len(got))
	}
}

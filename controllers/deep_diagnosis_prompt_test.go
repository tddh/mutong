package controllers

import (
	"strings"
	"testing"
)

// 1d：深度诊断提示词必须含新工具与镜像决策指引（防再漏——上次工具链改动漏了这条路径）
func TestDeepDiagnosisPromptContainsNewTools(t *testing.T) {
	for _, want := range []string{
		"update_workload_image",
		"rollout_restart_workload",
		"get_ownership_chain",
		"list_workload_revisions",
		"ImagePullBackOff",
		"禁止 restart_pod/delete_pod",
		"kubelet 已自动重启",
	} {
		if !strings.Contains(deepDiagnosisSystemPrompt, want) {
			t.Errorf("deepDiagnosisSystemPrompt 缺少 %q", want)
		}
	}
}
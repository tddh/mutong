package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagModel "gitee.com/tddh/mutong/models/diagnosis"
	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
	"gitee.com/tddh/mutong/services/executor"
)

const deepDiagnosisSystemPrompt = `你是 Kubernetes 故障排查 Agent。集群中出现了告警，请使用可用工具逐步排查（查看资源状态、日志、指标、拓扑关系等），找出根因并给出修复建议。

要求：
1. 必须先调用工具获取证据再下结论，不要凭空猜测。
2. 排查完成后只输出一个严格的 JSON 对象（不要 markdown，不要其他任何文字）：
{"summary":"简要结论","root_cause":"根因描述","confidence":0.0-1.0,"evidence":["证据1","证据2"],"remediation":{"action":"动作名","description":"修复说明","risk_level":"low|medium|high","auto_fixable":true}}
3. action 只能是以下值之一：restart_pod（重启 Pod，仅限进程假死但容器仍 Running）、rollout_restart（滚动重启 Deployment）、rollout_restart_workload（滚动重启 Deployment/StatefulSet/DaemonSet）、scale_deployment（扩缩容 Deployment）、scale_workload（扩缩容 Deployment/StatefulSet）、update_deployment_image（修改 Deployment 镜像）、update_workload_image（修改 Deployment/StatefulSet/DaemonSet 镜像）、adjust_resource_limits（调整 CPU/内存限制）、delete_pod（删除 Pod 由控制器重建）、rollout_undo（回滚 Deployment）、rollout_undo_workload（回滚 Deployment/StatefulSet）
4. update_deployment_image、update_workload_image、adjust_resource_limits、delete_pod、rollout_undo、rollout_undo_workload 的 risk_level 必须为 high
5. 镜像拉取失败（ImagePullBackOff/ErrImagePull）：先 get_ownership_chain 定位最终 owner，可修复（Deployment/StatefulSet/DaemonSet）则 list_workload_revisions 找上一版镜像后提议 update_workload_image；禁止 restart_pod/delete_pod（重启只会重走同样的拉取）。OOMKilled 后 kubelet 已自动重启容器，不要提议 restart_pod，根治是 adjust_resource_limits 或排查泄漏
6. confidence 要保守：证据充分才给高值，宁可低不可虚高
7. 配置类根因（quorum/集群成员/路由/认证）：inspect_resource 支持任意 Kind——用 inspect_resource(ConfigMap/Secret/StatefulSet) 读配置内容与 spec 核对（如 routes 节点数 vs 副本数）；Secret 只返回 keys。StatefulSet 副本数不足多数派时用 scale_workload 扩到满足 quorum，不要只重启
8. 处置核对：下结论前查执行/审批记录（get_alert_detail 含处置信息），叙述不得与已执行的处置矛盾`

// NewDeepDiagnoseFunc 构造"调工具深度排查"函数，供自动诊断管道在置信度不足时使用。
// 当前 LLM 提供者不支持 Eino 工具调用时返回 nil。
func (c *DiagnosisController) NewDeepDiagnoseFunc() executor.DeepDiagnoseFunc {
	provider, ok := c.chatManager.GetLLMProvider().(*diagnosis_svc.EinoLLMProvider)
	if !ok {
		c.logger.Warn("Deep diagnosis unavailable: LLM provider does not support tool calling")
		return nil
	}
	agent := diagnosis_svc.NewDiagnosisAgent(
		provider.GetChatModel(),
		diagnosis_svc.ConvertToEinoTools(c.mcpSrv.GetEinoToolDefsAndHandlers(), c.logger),
		c.logger,
	)

	return func(ctx context.Context, alert *alert_models.ProcessedAlert, base *diagModel.DiagnosisResult) (*diagModel.DiagnosisResult, error) {
		userMsg := fmt.Sprintf("告警: %s\n资源: %s/%s/%s\n节点: %s\n摘要: %s\n请排查并给出该故障的根因结论。",
			alert.Labels["alertname"], alert.ResourceType, alert.Namespace, alert.ResourceName,
			alert.NodeName, alert.Annotations["summary"])

		dctx, cancel := context.WithTimeout(ctx, 150*time.Second)
		defer cancel()
		dctx = diagnosis_svc.WithLLMSource(dctx, diagnosis_svc.LLMSourceDiagnosis)
		result, err := agent.Run(dctx, userMsg, deepDiagnosisSystemPrompt)
		if err != nil {
			return nil, fmt.Errorf("deep diagnosis agent failed: %w", err)
		}

		parsed, err := parseDeepDiagnosisJSON(result.Content)
		if err != nil {
			c.logger.Warn("Deep diagnosis output not parseable, keeping base result",
				zap.String("fingerprint", alert.Fingerprint), zap.Error(err))
			return nil, err
		}

		// Model output is untrusted. Risk is normalised and auto-fixability is
		// never granted from the model: every AI proposal requires approval.
		risk := strings.ToLower(strings.TrimSpace(parsed.Remediation.RiskLevel))
		switch risk {
		case "low", "medium", "high":
		default:
			risk = "high"
		}

		res := &diagModel.DiagnosisResult{
			ID:        base.ID,
			Timestamp: time.Now(),
			Request:   base.Request,
			Summary:   parsed.Summary,
			RootCauses: []diagModel.RootCause{{
				ResourceType: alert.ResourceType,
				ResourceName: alert.ResourceName,
				Namespace:    alert.Namespace,
				Confidence:   parsed.Confidence,
				Evidence:     parsed.Evidence,
			}},
			Remediations: []diagModel.RemediationSuggestion{{
				Action:      parsed.Remediation.Action,
				Description: parsed.Remediation.Description,
				RiskLevel:   risk,
				AutoFixable: false,
			}},
		}
		return res, nil
	}
}

type deepDiagnosisOutput struct {
	Summary     string   `json:"summary"`
	RootCause   string   `json:"root_cause"`
	Confidence  float64  `json:"confidence"`
	Evidence    []string `json:"evidence"`
	Remediation struct {
		Action      string `json:"action"`
		Description string `json:"description"`
		RiskLevel   string `json:"risk_level"`
		AutoFixable bool   `json:"auto_fixable"`
	} `json:"remediation"`
}

func parseDeepDiagnosisJSON(content string) (*deepDiagnosisOutput, error) {
	end := strings.LastIndex(content, "}")
	if end < 0 {
		return nil, fmt.Errorf("no JSON object found in agent output")
	}
	candidate := content[:end+1]
	var found *deepDiagnosisOutput
	// 遍历每个 '{' 起点，取最后一个包含必需字段的合法 JSON（最终回答通常在末尾）
	for {
		start := strings.Index(candidate, "{")
		if start < 0 {
			break
		}
		var out deepDiagnosisOutput
		if err := json.Unmarshal([]byte(candidate[start:]), &out); err == nil &&
			out.RootCause != "" && out.Remediation.Action != "" {
			found = &out
		}
		candidate = candidate[start+1:]
	}
	if found == nil {
		return nil, fmt.Errorf("no valid deep-diagnosis JSON in agent output")
	}
	return found, nil
}

package diagnosis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"gitee.com/tddh/mutong/interfaces"
	alert_models "gitee.com/tddh/mutong/models/alert"
	"gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/services/prompt"
)

type EinoLLMProvider struct {
	chatModel model.BaseChatModel
	timeout   time.Duration
	provider  string
	model     string
	endpoint  string
	promptMgr *prompt.Manager
	// embedder 独立向量化器：chat 走 eino，embedding 走 HTTP（OpenAI 兼容）。
	// eino 的 ChatModel 不提供 embedding，装配层注入专用 embedder。
	embedder interfaces.LLMProvider
}

func NewEinoLLMProvider(chatModel model.BaseChatModel, timeout time.Duration, provider, mdl, endpoint string) interfaces.LLMProvider {
	return &EinoLLMProvider{
		chatModel: chatModel,
		timeout:   timeout,
		provider:  provider,
		model:     mdl,
		endpoint:  endpoint,
	}
}

func (p *EinoLLMProvider) GetChatModel() model.BaseChatModel {
	return p.chatModel
}

func (p *EinoLLMProvider) SetPromptManager(mgr *prompt.Manager) {
	p.promptMgr = mgr
}

// WithEmbedder 注入独立向量化器（chat 与 embedding 职责分离）。
func (p *EinoLLMProvider) WithEmbedder(e interfaces.LLMProvider) *EinoLLMProvider {
	p.embedder = e
	return p
}

func (p *EinoLLMProvider) Diagnose(ctx context.Context, prompt interfaces.DiagnosisPrompt) (*interfaces.LLMDiagnosisResult, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	ctx = WithLLMSource(ctx, LLMSourceDiagnosis)

	messages := []*schema.Message{
		schema.SystemMessage(buildDiagnosisSystemPrompt(prompt, p.promptMgr)),
	}

	resp, err := p.chatModel.Generate(ctx, messages)
	if err != nil {
		return nil, err
	}

	return parseLLMResponse(resp.Content)
}

func (p *EinoLLMProvider) GeneratePostmortemInsights(ctx context.Context, prompt interfaces.PostmortemInsightsPrompt) (*interfaces.PostmortemInsightsResult, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	ctx = WithLLMSource(ctx, LLMSourcePostmortem)

	messages := []*schema.Message{
		schema.SystemMessage(buildPostmortemSystemPrompt(prompt)),
	}

	resp, err := p.chatModel.Generate(ctx, messages)
	if err != nil {
		return nil, err
	}

	return parsePostmortemResponse(resp.Content)
}

func buildDiagnosisSystemPrompt(prompt interfaces.DiagnosisPrompt, promptMgr *prompt.Manager) string {
	var buf bytes.Buffer

	if promptMgr != nil {
		buf.WriteString(promptMgr.Render(alertResourceKind(prompt.Alert)))
		buf.WriteString("\n\n")
	}

	buf.WriteString(oneShotDiagnosisHeader)
	buf.WriteString(diagnosisJSONContract)
	renderDiagnosisContext(&buf, prompt)
	return buf.String()
}

// buildAgentDiagnosisSystemPrompt Agent 模式系统提示：允许工具取数，最终输出 JSON。
// 与单次路径共享上下文渲染与 JSON 契约，仅头部指令不同。
func buildAgentDiagnosisSystemPrompt(prompt interfaces.DiagnosisPrompt, promptMgr *prompt.Manager) string {
	var buf bytes.Buffer
	if promptMgr != nil {
		buf.WriteString(promptMgr.Render(alertResourceKind(prompt.Alert)))
		buf.WriteString("\n\n")
	}
	buf.WriteString(agentDiagnosisHeader)
	buf.WriteString(diagnosisJSONContract)
	renderDiagnosisContext(&buf, prompt)
	return buf.String()
}

// alertResourceKind 从告警提取资源类型用于选择提示词模板（diagnosis_pod/deployment/node…）。
// Alert 实际为 *alert_models.ProcessedAlert；其它类型（测试 map 等）回退 default。
func alertResourceKind(alert interface{}) string {
	if pa, ok := alert.(*alert_models.ProcessedAlert); ok && pa != nil && pa.ResourceType != "" {
		return strings.ToLower(pa.ResourceType)
	}
	return "default"
}

const oneShotDiagnosisHeader = "You are a Kubernetes AIOps diagnosis engine. Analyze the provided alert and topology data to determine the root cause.\n\n" +
	"In addition to root cause analysis, you MUST analyze business impact. Review the BUSINESS IMPACT CONTEXT section to identify directly and indirectly affected business applications. DIRECT impacts are apps owning the alerted Kubernetes resource. INDIRECT impacts are downstream apps accessed via the CallsApp dependency chain (max 2 hops). Consider each app's criticality when assessing risk level. Output your ENTIRE response in Chinese (中文).\n\n"

const agentDiagnosisHeader = "You are a Kubernetes AIOps diagnosis engine with MCP tools. Investigate the root cause step by step: " +
	"start from the alert and topology context below, then gather missing evidence with targeted tool calls — " +
	"get_resource_metrics / query_metric_timeseries for metrics, get_pod_logs / get_pod_logs_es / get_error_logs for logs, " +
	"query_topology for dependencies, get_ownership_chain / list_workload_revisions for pod ownership and revision history, search_similar_cases for historical incidents. " +
	"For ImagePullBackOff/ErrImagePull/InvalidImageName/CreateContainerConfigError: the OWNERSHIP section already tells the final owner and repairability — if repairable (Deployment/StatefulSet/DaemonSet), remediation must propose update_workload_image with the previous good image from REVISION HISTORY (or list_workload_revisions); if the owner is Job/CronJob/CRD/static-Pod/bare-Pod, give manual guidance instead of an execution plan. NEVER suggest restart_pod or delete_pod for image pull failures (restart just repeats the same pull). " +
	"Prefer few, targeted calls over exhaustive scanning; stop investigating once evidence supports a conclusion. " +
	"You MUST also analyze business impact from the BUSINESS IMPACT CONTEXT section (DIRECT = apps owning the alerted resource, INDIRECT = downstream apps via CallsApp, max 2 hops). " +
	"After investigation, your FINAL response must be ONLY the JSON object described below — no markdown fences, no preamble. ALL text values in Chinese (中文).\n\n"

const diagnosisJSONContract = `Your final response must be a SINGLE JSON object containing ALL of these fields:
{
  "root_cause": "string - the root cause analysis in Chinese",
  "confidence": 0.0-1.0,
  "evidence": ["array of strings in Chinese"],
  "remediation": {
    "action": "string",
    "description": "string",
    "steps": ["array of strings"],
    "risk_level": "low|medium|high",
    "auto_fixable": false
  },
  "businessImpact": {
    "directImpacts": [
      {"appName": "...", "namespace": "...", "team": "...", "criticality": "...", "businessUnit": "...", "impactType": "direct", "hopDistance": 0, "impactPath": "...", "reasoning": "..."}
    ],
    "indirectImpacts": [
      {"appName": "...", "namespace": "...", "team": "...", "criticality": "...", "businessUnit": "...", "impactType": "indirect", "hopDistance": 1, "impactPath": "appA -> appB", "reasoning": "..."}
    ],
    "summary": "整体影响评估摘要（中文）",
    "riskLevel": "critical|high|medium|low"
  }
}

Guidelines:
- businessImpact.directImpacts and indirectImpacts MUST be arrays, NOT strings
- If no business impact data is available, use empty arrays []
- remediation.auto_fixable MUST always be false; execution decisions are made by the platform, not by you
- ALL text values (root_cause, evidence, descriptions, summary) MUST be in Chinese

`

func renderDiagnosisContext(buf *bytes.Buffer, prompt interfaces.DiagnosisPrompt) {
	fmt.Fprintf(buf, "ALERT: %+v\n\n", prompt.Alert)

	if prompt.TopologySnapshot != nil {
		renderTopologySnapshot(buf, prompt.TopologySnapshot)
	}

	if prompt.ImpactAssessment != nil {
		fmt.Fprintf(buf, "IMPACT: severity=%s, blast_radius=%d\n",
			prompt.ImpactAssessment.Severity,
			prompt.ImpactAssessment.BlastRadius)
		if prompt.ImpactAssessment.BusinessContext != "" {
			fmt.Fprintf(buf, "  Business context: %s\n", prompt.ImpactAssessment.BusinessContext)
		}
		fmt.Fprintln(buf)
	}

	if len(prompt.KnowledgeMatches) > 0 {
		fmt.Fprintln(buf, "KNOWLEDGE BASE MATCHES:")
		for _, m := range prompt.KnowledgeMatches {
			fmt.Fprintf(buf, "  - %s: %s\n", m.Action, m.Description)
		}
		fmt.Fprintln(buf)
	}

	if len(prompt.RelatedAlerts) > 0 {
		fmt.Fprintf(buf, "RELATED ALERTS: %v\n", prompt.RelatedAlerts)
	}

	if prompt.BusinessImpactContext != nil {
		if biCtx, ok := prompt.BusinessImpactContext.(*BusinessImpactContext); ok && biCtx != nil {
			fmt.Fprintln(buf, "BUSINESS IMPACT CONTEXT:")
			for _, app := range biCtx.DirectBusinessApps {
				fmt.Fprintf(buf, "  Direct: app=%s team=%s criticality=%s\n", app.AppName, app.Team, app.Criticality)
			}
			if len(biCtx.DownstreamCallChain) > 0 {
				fmt.Fprintln(buf, "  Call chains (who depends on this app):")
				for _, call := range biCtx.DownstreamCallChain {
					fmt.Fprintf(buf, "    %s/%s -> %s/%s (hop=%d)\n",
						call.Caller, call.CallerNS, call.Callee, call.CalleeNS, call.HopDistance)
				}
			}
			fmt.Fprintln(buf)
		}
	}
	if prompt.BusinessAppCalls != nil {
		fmt.Fprintln(buf, "SERVICE CALL CHAINS:")
		for _, up := range prompt.BusinessAppCalls.Upstreams {
			fmt.Fprintf(buf, "  Upstream: %s\n", up.AppName)
		}
		for _, down := range prompt.BusinessAppCalls.Downstreams {
			fmt.Fprintf(buf, "  Downstream: %s\n", down.AppName)
		}
		fmt.Fprintln(buf)
	}

}

// renderTopologySnapshot 共享拓扑渲染（eino 与 HTTP 两条路径复用）：
// 节点/边用 Kind/name 可读化（uid 保留供工具调用），附归属摘要与条件增强段。
func renderTopologySnapshot(buf *bytes.Buffer, topo *diagnosis.TopologySnapshot) {
	fmt.Fprintf(buf, "TOPOLOGY (%d nodes, %d edges):\n", len(topo.Nodes), len(topo.Edges))
	label := make(map[string]string, len(topo.Nodes))
	for _, n := range topo.Nodes {
		loc := n.Name
		if n.Namespace != "" {
			loc = n.Namespace + "/" + n.Name
		}
		label[n.UID] = n.Kind + " " + loc
		fmt.Fprintf(buf, "  Node: %s (uid: %s, deleted: %t)\n", label[n.UID], n.UID, n.IsDeleted)
	}
	for _, e := range topo.Edges {
		from, to := label[e.From], label[e.To]
		if from == "" {
			from = e.From
		}
		if to == "" {
			to = e.To
		}
		fmt.Fprintf(buf, "  Edge: %s -[%s]-> %s\n", from, e.Type, to)
	}
	fmt.Fprintln(buf)
	if topo.OwnershipSummary != "" {
		fmt.Fprintf(buf, "OWNERSHIP (归属链与可修复性，服务端已从图判定):\n%s\n", topo.OwnershipSummary)
	}
	if topo.ResourceDetail != "" {
		fmt.Fprintf(buf, "RESOURCE DETAIL (告警资源图快照，含容器状态/镜像/resourceVersion):\n%s\n", topo.ResourceDetail)
	}
	if topo.RevisionHistory != "" {
		fmt.Fprintf(buf, "REVISION HISTORY (归属 workload 历史版本；有上一版好镜像时优先改回，首次安装/仅一个版本时无历史可回滚，应修正当前镜像 tag/digest):\n%s\n", topo.RevisionHistory)
	}
	if topo.EventHistory != "" {
		fmt.Fprintf(buf, "EVENT HISTORY (图内事件，Events 边留存约 24h，含 API 侧 1h TTL 已过期的近期历史):\n%s\n", topo.EventHistory)
	}
}

// buildDiagnosisSystemPromptFromPrompt is an alias for buildDiagnosisSystemPrompt,
// used by the pipeline-based diagnosis path.
func buildDiagnosisSystemPromptFromPrompt(prompt interfaces.DiagnosisPrompt) string {
	return buildDiagnosisSystemPrompt(prompt, nil)
}

func buildPostmortemSystemPrompt(prompt interfaces.PostmortemInsightsPrompt) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, `你是一个 Kubernetes 故障复盘分析专家。请根据提供的故障上下文，生成复盘报告的核心内容。返回严格的 JSON 格式。

JSON 格式：
{
  "lessons_learned": ["经验教训1", "经验教训2"],
  "what_went_well": ["做得好的方面1"],
  "what_went_wrong": ["可以改进的方面1"],
  "contributing_factors": ["促成因素1", "促成因素2"],
  "action_items": [{"description": "改进项", "owner": "负责人", "priority": "high/medium/low", "exit_criteria": "验收标准", "category": "prevent/detect/mitigate"}],
  "resolution": "解决措施总结"
}

故障信息：
故障标题: %s
严重级别: %s
持续时间: %s
根因: %s
时间线: %s
告警名称: %s
资源: %s/%s
命名空间: %s
`, prompt.IncidentTitle, prompt.Severity, prompt.Duration, prompt.RootCause,
		prompt.Timeline, prompt.AlertName, prompt.ResourceKind, prompt.ResourceName, prompt.Namespace)

	if prompt.CausalChain != "" {
		fmt.Fprintf(&sb, "因果链: %s\n", prompt.CausalChain)
	}
	if prompt.ImpactSummary != "" {
		fmt.Fprintf(&sb, "影响摘要: %s\n", prompt.ImpactSummary)
	}
	if prompt.DiagnosisSummary != "" {
		fmt.Fprintf(&sb, "AI诊断摘要: %s\n", prompt.DiagnosisSummary)
	}
	if len(prompt.AffectedServices) > 0 {
		fmt.Fprintf(&sb, "受影响服务: %s\n", strings.Join(prompt.AffectedServices, ", "))
	}
	if prompt.MetricsSummary != "" {
		fmt.Fprintf(&sb, "关键指标: %s\n", prompt.MetricsSummary)
	}
	if prompt.LogsHighlights != "" {
		fmt.Fprintf(&sb, "关键日志: %s\n", prompt.LogsHighlights)
	}
	if prompt.ChatEvidence != "" {
		fmt.Fprintf(&sb, "\n对话确证（人工/AI 在排障对话中确认的结论，优先级高于首次诊断快照）:\n%s\n", prompt.ChatEvidence)
	}
	if prompt.ExecutionSummary != "" {
		fmt.Fprintf(&sb, "\n执行记录（审计事实，叙述不得与之矛盾）:\n%s\n", prompt.ExecutionSummary)
	}

	sb.WriteString(`
要求：
- lessons_learned: 至少2条，针对具体故障类型给出可落地的改进建议
- what_went_well: 故障处理过程中做得好的方面（如快速响应、有效协作等），至少1条
- what_went_wrong: 故障处理过程中可以改进的方面（如告警延迟、文档缺失等），至少2条
- contributing_factors: 除了根因外，哪些系统/流程/组织条件促成了故障发生，至少2条
- action_items: 至少2条，包含明确的负责人、优先级、验收标准和分类
  - category 取值为 prevent（预防）/ detect（检测）/ mitigate（缓解）
  - exit_criteria 描述该项完成的可验证标准
- resolution: 用1-2句话总结故障的解决措施或当前状态；必须与执行记录一致，不得把人工处置说成"自行恢复"
- 根因与处置叙述优先采用对话确证；对话确证与首次快照冲突时以对话确证为准
- 所有内容使用中文`)

	return sb.String()
}

func parseLLMResponse(content string) (*interfaces.LLMDiagnosisResult, error) {
	cleaned := strings.TrimSpace(content)
	if strings.HasPrefix(cleaned, "```") {
		if start := strings.Index(cleaned, "\n"); start > -1 {
			cleaned = cleaned[start+1:]
		}
		cleaned = strings.TrimSpace(cleaned)
		cleaned = strings.TrimSuffix(cleaned, "```")
		cleaned = strings.TrimSpace(cleaned)
	}

	var result interfaces.LLMDiagnosisResult
	if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
		// Agent 最终输出可能带少量前后缀文本：截取首个 {...} 块重试
		if start := strings.Index(cleaned, "{"); start >= 0 {
			if end := strings.LastIndex(cleaned, "}"); end > start {
				if err2 := json.Unmarshal([]byte(cleaned[start:end+1]), &result); err2 == nil {
					return &result, nil
				}
			}
		}
		return nil, fmt.Errorf("failed to parse LLM response JSON: %w", err)
	}
	return &result, nil
}

func parsePostmortemResponse(content string) (*interfaces.PostmortemInsightsResult, error) {
	cleaned := strings.TrimSpace(content)
	if strings.HasPrefix(cleaned, "```") {
		if start := strings.Index(cleaned, "\n"); start > -1 {
			cleaned = cleaned[start+1:]
		}
		cleaned = strings.TrimSpace(cleaned)
		cleaned = strings.TrimSuffix(cleaned, "```")
		cleaned = strings.TrimSpace(cleaned)
	}

	var result interfaces.PostmortemInsightsResult
	if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
		return nil, fmt.Errorf("failed to parse postmortem JSON: %w", err)
	}
	return &result, nil
}

func (p *EinoLLMProvider) GenerateEmbedding(ctx context.Context, text string) ([]float32, error) {
	if p.embedder == nil {
		return nil, fmt.Errorf("embedding 未配置：EinoLLMProvider 需要注入独立 embedder（装配层 WithEmbedder）")
	}
	return p.embedder.GenerateEmbedding(ctx, text)
}

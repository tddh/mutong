package retrospective

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_model "gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/models/retrospective"
)

// chatConfirmationKeywords 对话确证信号：人工/AI 在对话中给出的根因结论或处置动作。
// 只摘录含这些信号的消息，避免把全部闲聊灌进 LLM。
var chatConfirmationKeywords = []string{
	"根因", "确认", "确证", "原因是", "因为", "quorum", "多数派",
	"扩容", "缩容", "副本", "重启", "回滚", "修复", "处置", "已恢复", "自行恢复",
	"routes", "配置", "cm", "configmap", "secret",
}

// enrichFromChatEvidence 把对话中确证的根因/处置引入复盘（N7）。
// 会话定位双路：alert_fingerprint 匹配 + 资源 kind/name/ns + 故障时间窗匹配
// （资源入口创建的会话 alert_fingerprint 为空，只按指纹会漏）。
// 消息先按 (role, content) 去重（F4 存量重复兜底），再摘录确证段。
func (s *Service) enrichFromChatEvidence(ctx context.Context, report *retrospective.PostmortemReport, alert *alert_models.ProcessedAlert, fingerprint string) {
	if s.db == nil || alert == nil {
		return
	}
	sessionIDs := s.findRelatedSessions(ctx, alert, fingerprint)
	if len(sessionIDs) == 0 {
		return
	}

	var confirmations []string
	for _, sid := range sessionIDs {
		msgs := s.loadDedupedMessages(ctx, sid)
		for _, m := range msgs {
			if m.Role != "user" && m.Role != "assistant" {
				continue
			}
			if !containsConfirmation(m.Content) {
				continue
			}
			text := truncateForEvidence(m.Content, 400)
			confirmations = append(confirmations, fmt.Sprintf("[%s/%s] %s", sid, m.Role, text))
		}
		report.EvidenceSources = append(report.EvidenceSources, "chat_session:"+sid)
	}
	if len(confirmations) == 0 {
		return
	}
	// 控制总量：最多 12 条，优先靠后的结论（对话后段通常是确证）
	if len(confirmations) > 12 {
		confirmations = confirmations[len(confirmations)-12:]
	}
	report.ChatConfirmations = confirmations

	// 对话确证优先级高于首次快照：最后一条 assistant 确证作为根因候选，
	// 保留 AIGenerated 原值，Final 标注来源。
	for i := len(confirmations) - 1; i >= 0; i-- {
		if strings.Contains(confirmations[i], "/assistant]") {
			text := strings.SplitN(confirmations[i], "] ", 2)[1]
			report.RootCause.Final = fmt.Sprintf("%s（来源：对话确证）", text)
			break
		}
	}
	s.logger.Info("Postmortem enriched with chat evidence",
		zap.String("fingerprint", fingerprint),
		zap.Int("sessions", len(sessionIDs)),
		zap.Int("confirmations", len(confirmations)))
}

// findRelatedSessions 双路定位会话：指纹匹配 + 资源匹配（时间窗覆盖故障期）。
func (s *Service) findRelatedSessions(ctx context.Context, alert *alert_models.ProcessedAlert, fingerprint string) []string {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	seen := map[string]bool{}
	var ids []string
	add := func(sid string) {
		if sid != "" && !seen[sid] {
			seen[sid] = true
			ids = append(ids, sid)
		}
	}

	if fingerprint != "" {
		var byFP []diagnosis_model.ChatSessionModel
		if err := s.db.WithContext(qctx).Where("alert_fingerprint = ?", fingerprint).Find(&byFP).Error; err == nil {
			for _, m := range byFP {
				add(m.ID)
			}
		}
	}

	if alert.ResourceName != "" {
		// 资源入口会话：kind/name/ns 匹配，创建时间落在故障窗内（开始前 1h 到结束后 24h）
		windowStart := alert.StartsAt.Add(-time.Hour)
		windowEnd := time.Now()
		if !alert.EndsAt.IsZero() {
			windowEnd = alert.EndsAt.Add(24 * time.Hour)
		}
		var byResource []diagnosis_model.ChatSessionModel
		q := s.db.WithContext(qctx).
			Where("resource_name = ? AND created_at BETWEEN ? AND ?", alert.ResourceName, windowStart, windowEnd)
		if alert.Namespace != "" {
			q = q.Where("namespace = ?", alert.Namespace)
		}
		if alert.ResourceType != "" {
			q = q.Where("resource_kind = ?", alert.ResourceType)
		}
		if err := q.Find(&byResource).Error; err == nil {
			for _, m := range byResource {
				add(m.ID)
			}
		}
	}
	return ids
}

// loadDedupedMessages 读取会话消息并按 (role, content) 去重（存量重复归档兜底），按 id 保序。
func (s *Service) loadDedupedMessages(ctx context.Context, sessionID string) []diagnosis_model.ChatMessageModel {
	var rows []diagnosis_model.ChatMessageModel
	if err := s.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("id ASC").Find(&rows).Error; err != nil {
		s.logger.Warn("Failed to load chat messages for postmortem", zap.String("session_id", sessionID), zap.Error(err))
		return nil
	}
	seen := map[string]bool{}
	out := make([]diagnosis_model.ChatMessageModel, 0, len(rows))
	for _, r := range rows {
		key := r.Role + "\x00" + r.Content
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func containsConfirmation(content string) bool {
	lower := strings.ToLower(content)
	for _, kw := range chatConfirmationKeywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func truncateForEvidence(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// chatEvidenceText 渲染对话确证供 LLM 输入。
func chatEvidenceText(report *retrospective.PostmortemReport) string {
	if len(report.ChatConfirmations) == 0 {
		return ""
	}
	return strings.Join(report.ChatConfirmations, "\n")
}

// executionSummaryText 渲染执行记录供 LLM 输入（叙述不得与之矛盾）。
func executionSummaryText(report *retrospective.PostmortemReport) string {
	if len(report.ExecutionActions) == 0 {
		return ""
	}
	var lines []string
	for _, a := range report.ExecutionActions {
		status := "失败/被拒"
		if a.Success {
			status = "成功"
		}
		lines = append(lines, fmt.Sprintf("%s %s → %s [%s] 审批人:%s 自动:%v 说明:%s",
			a.Timestamp.Format(time.RFC3339), a.Action, a.Target, status, a.ApprovedBy, a.AutoExecuted, a.Message))
	}
	return strings.Join(lines, "\n")
}

// hasSuccessfulExecution 报告是否含成功执行的修复动作（LLM 叙述不得与之矛盾）。
func hasSuccessfulExecution(report *retrospective.PostmortemReport) bool {
	for _, a := range report.ExecutionActions {
		if a.Success {
			return true
		}
	}
	return false
}

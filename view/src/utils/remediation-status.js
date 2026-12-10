// 修复状态派生：从执行审计记录（API.executor.audit）派生告警的修复进展徽章。
// 只读聚合，不写回告警记录（keep #5259 的覆盖富化 bug 是反面教材）。
// 消息串是执行器契约（verify.go recurrenceOutcome / proposalAndRecord），改动需同步。

/**
 * @param {Array} auditLogs 审计记录数组（{plan, result, approvedBy, timestamp}）
 * @returns {{badge: string, text: string, color: string, latest: object|null}|null}
 *   color 为语义 token 字符串（如 'var(--st-warning-fg)'），供内联 style 使用，随主题切换
 */
export function deriveRemediationStatus(auditLogs) {
  if (!Array.isArray(auditLogs) || auditLogs.length === 0) return null
  // 取最新一条（按 timestamp；重复审计行不影响）
  const latest = [...auditLogs].sort(
    (a, b) => new Date(b.timestamp || 0) - new Date(a.timestamp || 0),
  )[0]
  const success = latest.result?.success === true
  const msg = latest.result?.message || ''
  const approved = !!latest.approvedBy

  // 按序匹配：消息串规则先于通用 success/失败行
  if (!success && msg.includes('pending approval') && !approved) {
    return { badge: '🟡', text: '修复待审批', color: 'var(--st-warning-fg)', latest }
  }
  if (success && msg.includes('执行验证通过')) {
    return { badge: '🟢', text: '修复已验证', color: 'var(--st-success-fg)', latest }
  }
  if (success && msg.includes('就绪·待告警恢复确认')) {
    return { badge: '⏳', text: '就绪·待告警恢复确认', color: 'var(--accent)', latest }
  }
  if (success) {
    return { badge: '⏳', text: '执行中·验证中', color: 'var(--accent)', latest }
  }
  if (!success && msg.includes('就绪但告警未恢复')) {
    // 仅历史审计（1e 后不再产生此串）
    return { badge: '🟠', text: '已执行·根因未消除', color: 'var(--sev-error-fg)', latest }
  }
  return { badge: '🔴', text: '修复失败·需人工', color: 'var(--st-danger-fg)', latest }
}
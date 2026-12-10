import { describe, it, expect } from 'vitest'
import { deriveRemediationStatus } from './remediation-status.js'

const rec = (success, message, approvedBy = '', timestamp = '2026-12-02T13:00:00Z') => ({
  result: { success, message },
  approvedBy,
  timestamp,
  plan: { action: 'update_workload_image', target: 'default/nginx' },
})

describe('deriveRemediationStatus', () => {
  it('空数组/非数组 → null', () => {
    expect(deriveRemediationStatus([])).toBeNull()
    expect(deriveRemediationStatus(null)).toBeNull()
    expect(deriveRemediationStatus(undefined)).toBeNull()
  })

  it('待审批 → 🟡', () => {
    const r = deriveRemediationStatus([rec(false, 'pending approval (not auto-executed)')])
    expect(r.badge).toBe('🟡')
    expect(r.text).toBe('修复待审批')
    expect(r.color).toBe('var(--st-warning-fg)')
  })

  it('执行验证通过 → 🟢', () => {
    const r = deriveRemediationStatus([rec(true, 'updated image | 执行验证通过: rollout 完成', 'admin')])
    expect(r.badge).toBe('🟢')
    expect(r.color).toBe('var(--st-success-fg)')
  })

  it('就绪·待告警恢复确认（1e 新语义）→ ⏳', () => {
    const r = deriveRemediationStatus([rec(true, 'updated image | 就绪·待告警恢复确认（resolved 链路延迟内属正常）: rollout 完成', 'admin')])
    expect(r.badge).toBe('⏳')
    expect(r.text).toBe('就绪·待告警恢复确认')
    expect(r.color).toBe('var(--accent)')
  })

  it('success 无验证串 → ⏳ 执行中·验证中', () => {
    const r = deriveRemediationStatus([rec(true, 'updated image for Deployment', 'admin')])
    expect(r.badge).toBe('⏳')
    expect(r.text).toBe('执行中·验证中')
    expect(r.color).toBe('var(--accent)')
  })

  it('历史旧串「就绪但告警未恢复」→ 🟠', () => {
    const r = deriveRemediationStatus([rec(false, 'updated image | 就绪但告警未恢复（根因未消除）', 'admin')])
    expect(r.badge).toBe('🟠')
    expect(r.color).toBe('var(--sev-error-fg)')
  })

  it('其余失败 → 🔴', () => {
    const r = deriveRemediationStatus([rec(false, 'pod 状态为 Pending，拒绝重启', 'admin')])
    expect(r.badge).toBe('🔴')
    expect(r.color).toBe('var(--st-danger-fg)')
  })

  it('多条取最新（按 timestamp）', () => {
    const old = rec(false, 'pending approval (not auto-executed)', '', '2026-12-02T12:00:00Z')
    const newer = rec(true, 'updated image | 执行验证通过: ok', 'admin', '2026-12-02T13:00:00Z')
    const r = deriveRemediationStatus([old, newer])
    expect(r.badge).toBe('🟢')
    expect(r.latest).toBe(newer)
  })

  it('已审批的 pending 串不算待审批（approvedBy 非空）', () => {
    const r = deriveRemediationStatus([rec(false, 'pending approval: action is not allowed', 'admin')])
    expect(r.badge).toBe('🔴')
  })
})
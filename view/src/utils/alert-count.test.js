import { describe, it, expect } from 'vitest'
import { alertCountLabel } from './alert-count.js'

const firing = { status: 'firing' }
const resolved = { status: 'resolved' }

describe('alertCountLabel', () => {
  it('未勾选显示已恢复 → 共 N 条活跃告警', () => {
    expect(alertCountLabel([firing, firing], false)).toBe('共 2 条活跃告警')
    expect(alertCountLabel([], false)).toBe('共 0 条活跃告警')
  })

  it('勾选后全 resolved → 活跃 0，不把已恢复计为活跃', () => {
    expect(alertCountLabel(Array(15).fill(resolved), true)).toBe('活跃 0 条 · 已恢复 15 条')
  })

  it('勾选后混合 → 按 status 拆分', () => {
    expect(alertCountLabel([firing, resolved, resolved], true)).toBe('活跃 1 条 · 已恢复 2 条')
  })

  it('非数组/空值安全降级', () => {
    expect(alertCountLabel(null, true)).toBe('活跃 0 条 · 已恢复 0 条')
    expect(alertCountLabel(undefined, false)).toBe('共 0 条活跃告警')
  })
})
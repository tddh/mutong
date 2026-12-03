import { describe, it, expect } from 'vitest'
import { toDatetimeLocal, localInputToRFC3339 } from './datetime.js'

// 回归：时间窗必须按浏览器本地时区显示与提交。
// 旧实现 toISOString().slice(0,16) 把 UTC 墙钟填进 datetime-local，
// 后端 parseTimeFlexible 按服务器时区解析，+0800 下窗口整体早 8 小时。
describe('datetime 时间窗工具', () => {
  it('toDatetimeLocal 输出本地墙钟而非 UTC', () => {
    // 本地 2026-12-03 02:00（+0800 下 UTC 是 12-02 18:00）
    const d = new Date(2026, 11, 3, 2, 0, 0)
    expect(toDatetimeLocal(d)).toBe('2026-12-03T02:00')
  })

  it('localInputToRFC3339 按本地时区解释并带时区提交', () => {
    const s = '2026-12-03T15:00'
    const out = localInputToRFC3339(s)
    // 与浏览器把该输入当本地时间的语义一致
    expect(new Date(out).getTime()).toBe(new Date(2026, 11, 3, 15, 0, 0).getTime())
    expect(out).toMatch(/(Z|[+-]\d{2}:\d{2})$/)
  })

  it('往返一致：本地墙钟 → RFC3339 → 同一时刻', () => {
    const d = new Date(2026, 11, 3, 0, 0, 0)
    const round = new Date(localInputToRFC3339(toDatetimeLocal(d)))
    expect(round.getTime()).toBe(d.getTime())
  })

  it('已带时区的值原样返回，空值返回空串', () => {
    expect(localInputToRFC3339('2026-12-03T07:00:00Z')).toBe('2026-12-03T07:00:00Z')
    expect(localInputToRFC3339('2026-12-03T15:00:00+08:00')).toBe('2026-12-03T15:00:00+08:00')
    expect(localInputToRFC3339('')).toBe('')
    expect(toDatetimeLocal(new Date('invalid'))).toBe('')
  })

  it('endBoundary 补到分钟末尾，同一分钟内生成的记录不被漏掉', () => {
    const out = localInputToRFC3339('2026-12-03T15:00', { endBoundary: true })
    const generated = new Date(2026, 11, 3, 15, 0, 17).getTime()
    expect(new Date(out).getTime()).toBeGreaterThanOrEqual(generated)
    const start = localInputToRFC3339('2026-12-03T00:00')
    expect(new Date(start).getTime()).toBe(new Date(2026, 11, 3, 0, 0, 0).getTime())
    expect(localInputToRFC3339('2026-12-03T15:00:30', { endBoundary: true })).toBe(
      new Date(2026, 11, 3, 15, 0, 30).toISOString()
    )
    expect(localInputToRFC3339('2026-12-03T07:00:00Z', { endBoundary: true })).toBe('2026-12-03T07:00:00Z')
  })
})

import { describe, it, expect } from 'vitest'
import {
  withinWindow,
  aggregateSeverity,
  hourlyBuckets,
  dailyTrendValues,
  severityOf,
  mergeEvents,
  nodeReady,
  HOUR_MS,
} from './dashboard.js'

// 固定"现在"= 本地 2026-12-03 12:00，窗口 [12-02 12:00, 12-03 12:00]，跨日边界可精确断言
const NOW = new Date(2026, 11, 3, 12, 0, 0).getTime()
const iso = (ms) => new Date(ms).toISOString()
const at = (dayOffsetHours, min = 0) => NOW + dayOffsetHours * HOUR_MS + min * 60e3

const alert = (over = {}) => ({
  status: 'firing',
  labels: { severity: 'warning', alertname: 'TestAlert' },
  startsAt: iso(at(-1)),
  ...over,
})

describe('severityOf', () => {
  it('critical/error 归 critical，大小写不敏感', () => {
    expect(severityOf(alert({ labels: { severity: 'CRITICAL' } }))).toBe('critical')
    expect(severityOf(alert({ labels: { severity: 'Error' } }))).toBe('critical')
  })
  it('severity 缺失或未知值降级 other，不抛错', () => {
    expect(severityOf(alert({ labels: {} }))).toBe('other')
    expect(severityOf(alert({ labels: { severity: 'page' } }))).toBe('other')
    expect(severityOf(null)).toBe('other')
    expect(severityOf({})).toBe('other')
  })
})

describe('withinWindow', () => {
  it('保留窗口内记录，剔除窗外与未来时间', () => {
    const inside = alert({ startsAt: iso(at(-23, -59)) })
    const boundary = alert({ startsAt: iso(at(-24)) }) // 恰好 24h 前，含
    const outside = alert({ startsAt: iso(at(-24, -1)) })
    const future = alert({ startsAt: iso(at(1)) })
    const out = withinWindow([inside, boundary, outside, future], NOW)
    expect(out).toEqual([inside, boundary])
  })
  it('缺 startsAt / 非法时间 / Go 零值剔除', () => {
    const bad = [
      alert({ startsAt: undefined }),
      alert({ startsAt: 'not-a-date' }),
      alert({ startsAt: '0001-01-01T00:00:00Z' }),
    ]
    expect(withinWindow(bad, NOW)).toEqual([])
  })
  it('空数组与非数组安全', () => {
    expect(withinWindow([], NOW)).toEqual([])
    expect(withinWindow(null, NOW)).toEqual([])
  })
})

describe('aggregateSeverity', () => {
  it('只计 firing；resolved 单独计数不进严重度桶', () => {
    const out = aggregateSeverity([
      alert({ labels: { severity: 'critical' } }),
      alert(),
      alert({ labels: { severity: 'info' } }),
      alert({ status: 'resolved', labels: { severity: 'critical' } }),
    ])
    expect(out).toEqual({ critical: 1, warning: 1, info: 1, other: 0, total: 3, resolved: 1 })
  })
  it('severity 缺失计入 other', () => {
    const out = aggregateSeverity([alert({ labels: {} })])
    expect(out.other).toBe(1)
    expect(out.total).toBe(1)
  })
  it('空输入全零', () => {
    expect(aggregateSeverity([])).toEqual({
      critical: 0,
      warning: 0,
      info: 0,
      other: 0,
      total: 0,
      resolved: 0,
    })
    expect(aggregateSeverity(undefined).total).toBe(0)
  })
})

describe('hourlyBuckets', () => {
  it('24 个零填充桶，桶时间连续且覆盖窗口', () => {
    const bs = hourlyBuckets([], NOW)
    expect(bs).toHaveLength(24)
    expect(bs.every((b) => b.count === 0)).toBe(true)
    expect(bs[0].t).toBe(NOW - 24 * HOUR_MS)
    expect(bs[23].t + HOUR_MS).toBe(NOW)
  })
  it('跨日边界：昨天 12:30 与今天 11:59 各落正确的桶', () => {
    const yesterday = alert({ startsAt: iso(at(-23, -30)) }) // 12-02 12:30 → 桶 0
    const today = alert({ startsAt: iso(at(0, -1)) }) // 12-03 11:59 → 桶 23
    const bs = hourlyBuckets([yesterday, today], NOW)
    expect(bs[0].count).toBe(1)
    expect(bs[23].count).toBe(1)
    expect(bs.reduce((s, b) => s + b.count, 0)).toBe(2)
  })
  it('resolved 记录同样计入触发桶（触发事实不因恢复消失）', () => {
    const bs = hourlyBuckets([alert({ status: 'resolved', startsAt: iso(at(-2)) })], NOW)
    expect(bs[22].count).toBe(1)
  })
  it('缺 startsAt / 窗外记录不进桶；恰好 now 落末桶', () => {
    const bs = hourlyBuckets(
      [
        alert({ startsAt: undefined }),
        alert({ startsAt: iso(at(-25)) }),
        alert({ startsAt: iso(NOW) }),
      ],
      NOW,
    )
    expect(bs.reduce((s, b) => s + b.count, 0)).toBe(1)
    expect(bs[23].count).toBe(1)
  })
})

describe('dailyTrendValues', () => {
  it('乱序输入按日期升序输出 count 序列', () => {
    const pts = [
      { date: iso(at(-24)), count: 5 },
      { date: iso(at(-72)), count: 2 },
      { date: iso(at(-48)), count: 3 },
    ]
    expect(dailyTrendValues(pts)).toEqual([2, 3, 5])
  })
  it('date 缺失/非法剔除，count 缺失按 0', () => {
    const pts = [
      { date: iso(at(-48)), count: 1 },
      { count: 9 },
      { date: 'bad', count: 9 },
      { date: iso(at(-24)) },
    ]
    expect(dailyTrendValues(pts)).toEqual([1, 0])
  })
  it('空与非数组安全', () => {
    expect(dailyTrendValues([])).toEqual([])
    expect(dailyTrendValues(null)).toEqual([])
  })
})

describe('nodeReady', () => {
  const define = (status) => ({ status: { conditions: [{ type: 'Ready', status }] } })
  it('Ready condition True/False → ready/notready', () => {
    expect(nodeReady(define('True'))).toBe('ready')
    expect(nodeReady(define('False'))).toBe('notready')
    expect(nodeReady(define('Unknown'))).toBe('notready')
  })
  it('JSON 字符串与双重编码字符串均可解析', () => {
    expect(nodeReady(JSON.stringify(define('True')))).toBe('ready')
    expect(nodeReady(JSON.stringify(JSON.stringify(define('False'))))).toBe('notready')
  })
  it('缺 conditions / 缺 Ready / 坏 JSON → unknown，不猜测', () => {
    expect(nodeReady({})).toBe('unknown')
    expect(nodeReady({ status: { conditions: [{ type: 'DiskPressure', status: 'False' }] } })).toBe('unknown')
    expect(nodeReady('{broken')).toBe('unknown')
    expect(nodeReady(undefined)).toBe('unknown')
  })
})

describe('mergeEvents', () => {
  const firing = alert({
    startsAt: iso(at(-3)),
    labels: { severity: 'critical', alertname: 'KubePodCrashLooping', cluster: 'tddh-test', namespace: 'prod' },
  })
  const resolved = alert({
    status: 'resolved',
    startsAt: iso(at(-5)),
    endsAt: iso(at(-2)),
    labels: { severity: 'warning', alertname: 'NodeNotReady', cluster: 'base' },
  })
  const report = {
    generatedAt: iso(at(-4)),
    summary: { total: 3, critical: 1, warning: 2, info: 0 },
  }
  const audit = {
    timestamp: iso(at(-1)),
    plan: { action: 'restart_pod', target: 'prod/api-server' },
    result: { success: true, message: '执行验证通过' },
  }

  it('三类事件合并且按时间倒序', () => {
    const out = mergeEvents({ alerts: [firing, resolved], reports: [report], audits: [audit] })
    // resolved 产生触发+恢复两条 → 共 5 条
    expect(out).toHaveLength(5)
    const times = out.map((e) => e.time)
    expect([...times].sort((a, b) => b - a)).toEqual(times)
    expect(out[0].title).toBe('修复已验证')
    expect(out[0].detail).toBe('restart_pod · prod/api-server')
    const rec = out.find((e) => e.kind === 'alert-resolved')
    expect(rec.title).toBe('告警恢复 · NodeNotReady')
    expect(rec.detail).toContain('持续 3h 0m')
    const insp = out.find((e) => e.kind === 'inspection')
    expect(insp.title).toBe('巡检完成 · 3 项异常')
    expect(insp.detail).toBe('critical ×1 · warning ×2')
  })
  it('limit 截断只留最新 N 条', () => {
    const out = mergeEvents({ alerts: [firing, resolved], reports: [report], audits: [audit] }, 2)
    expect(out).toHaveLength(2)
    expect(out[0].time).toBe(at(-1))
    expect(out[1].time).toBe(at(-2))
  })
  it('resolved 缺 endsAt / endsAt 早于 startsAt / Go 零值不产生恢复事件', () => {
    const noEnd = { ...resolved, endsAt: undefined }
    const badEnd = { ...resolved, endsAt: iso(at(-6)) }
    const zeroEnd = { ...resolved, endsAt: '0001-01-01T00:00:00Z' }
    const out = mergeEvents({ alerts: [noEnd, badEnd, zeroEnd] })
    expect(out.every((e) => e.kind === 'alert-firing')).toBe(true)
    expect(out).toHaveLength(3)
  })
  it('缺时间戳的记录整体剔除，不冒充最新事件', () => {
    const out = mergeEvents({
      alerts: [alert({ startsAt: undefined })],
      reports: [{ summary: { total: 1 } }],
      audits: [{ plan: {}, result: { success: true } }],
    })
    expect(out).toEqual([])
  })
  it('无异常巡检显示无异常并用成功色', () => {
    const out = mergeEvents({ reports: [{ generatedAt: iso(at(-1)), summary: { total: 0 } }] })
    expect(out[0].title).toBe('巡检完成 · 无异常')
    expect(out[0].color).toBe('var(--st-success-fg)')
  })
  it('空源与非数组安全', () => {
    expect(mergeEvents({})).toEqual([])
    expect(mergeEvents(null)).toEqual([])
    expect(mergeEvents({ alerts: null, reports: 'x', audits: 1 })).toEqual([])
  })
})
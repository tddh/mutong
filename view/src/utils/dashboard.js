// 仪表盘数据层：纯聚合函数 + 取数编排。
// 纪律与 stats.js 一致：失败必须向上抛或落到可见错误态，不得回退假数据；
// 没有历史存储的指标（资源/节点/Pod/被抑制）不造曲线、不编造 delta。
import { API } from './api.js'
import { deriveRemediationStatus } from './remediation-status.js'

export const HOUR_MS = 3600e3

// 严重度 → 语义色 token（donut / 趋势 / 事件流共用单源）
export const SEV_COLOR = {
  critical: 'var(--sev-critical-fg)',
  warning: 'var(--sev-warning-fg)',
  info: 'var(--sev-info-fg)',
  other: 'var(--st-neutral-fg)',
}

// Go time.Time 零值序列化为 0001-01-01，解析结果是合法但无意义的负毫秒数，按缺失处理
function parseTime(v) {
  const t = Date.parse(v)
  return Number.isNaN(t) || t <= 0 ? null : t
}

/** severity 归一：critical/error → critical；缺失或未知值降级 other，不抛错 */
export function severityOf(alert) {
  const s = (alert?.labels?.severity || '').toLowerCase()
  if (s === 'critical' || s === 'error') return 'critical'
  if (s === 'warning' || s === 'info') return s
  return 'other'
}

/** 近 hours 小时窗口（按 startsAt，[now-hours, now]）；缺时间/未来时间剔除 */
export function withinWindow(alerts, now, hours = 24) {
  const list = Array.isArray(alerts) ? alerts : []
  const start = now - hours * HOUR_MS
  return list.filter((a) => {
    const t = parseTime(a?.startsAt)
    return t !== null && t >= start && t <= now
  })
}

/** 严重度聚合：只计 firing（resolved 单独计数供口径说明），输入应为窗口内记录 */
export function aggregateSeverity(alerts) {
  const out = { critical: 0, warning: 0, info: 0, other: 0, total: 0, resolved: 0 }
  const list = Array.isArray(alerts) ? alerts : []
  for (const a of list) {
    if (a?.status === 'resolved') {
      out.resolved++
      continue
    }
    out[severityOf(a)]++
    out.total++
  }
  return out
}

/** 每小时触发数分桶（含 resolved：触发事实不因恢复而消失）；零填充保证轴完整 */
export function hourlyBuckets(alerts, now, hours = 24) {
  const start = now - hours * HOUR_MS
  const buckets = Array.from({ length: hours }, (_, i) => ({ t: start + i * HOUR_MS, count: 0 }))
  const list = Array.isArray(alerts) ? alerts : []
  for (const a of list) {
    const t = parseTime(a?.startsAt)
    if (t === null || t < start || t > now) continue
    buckets[Math.min(hours - 1, Math.floor((t - start) / HOUR_MS))].count++
  }
  return buckets
}

/** 巡检趋势 → 按日期升序的每日异常数（date 缺失/非法的点剔除） */
export function dailyTrendValues(points) {
  const list = Array.isArray(points) ? points : []
  return list
    .map((p) => ({ t: parseTime(p?.date), count: Number(p?.count) || 0 }))
    .filter((p) => p.t !== null)
    .sort((a, b) => a.t - b.t)
    .map((p) => p.count)
}

/** Node resource_define → Ready 状态。define 可能是对象或（双重）JSON 字符串 */
export function nodeReady(define) {
  let d = define
  for (let i = 0; i < 2 && typeof d === 'string'; i++) {
    try {
      d = JSON.parse(d)
    } catch {
      return 'unknown'
    }
  }
  const conds = d?.status?.conditions
  if (!Array.isArray(conds)) return 'unknown'
  const ready = conds.find((c) => c?.type === 'Ready')
  if (!ready) return 'unknown'
  return ready.status === 'True' ? 'ready' : 'notready'
}

function formatDuration(ms) {
  const m = Math.round(ms / 60000)
  if (m < 1) return '不足 1 分钟'
  const h = Math.floor(m / 60)
  return h > 0 ? `${h}h ${m % 60}m` : `${m}m`
}

/**
 * 合并三类事件为时间线（倒序取前 limit 条）：
 * 告警触发(startsAt)/恢复(endsAt)、巡检报告(generatedAt)、执行审计(timestamp)。
 * 时间缺失/非法的记录剔除；修复状态文案复用 remediation-status 的后端契约。
 */
export function mergeEvents(sources, limit = 10) {
  const { alerts = [], reports = [], audits = [] } = sources || {}
  const out = []

  for (const a of Array.isArray(alerts) ? alerts : []) {
    const labels = a?.labels || {}
    const name = labels.alertname || '未命名告警'
    const where = [labels.cluster, labels.namespace, labels.pod || labels.node || labels.instance]
      .filter(Boolean)
      .join(' / ')
    const st = parseTime(a?.startsAt)
    if (st !== null) {
      out.push({
        time: st,
        kind: 'alert-firing',
        color: SEV_COLOR[severityOf(a)],
        title: `告警触发 · ${name}`,
        detail: where,
      })
    }
    if (a?.status === 'resolved') {
      const en = parseTime(a?.endsAt)
      if (en !== null && st !== null && en > st) {
        out.push({
          time: en,
          kind: 'alert-resolved',
          color: 'var(--st-success-fg)',
          title: `告警恢复 · ${name}`,
          detail: [where, `持续 ${formatDuration(en - st)}`].filter(Boolean).join(' · '),
        })
      }
    }
  }

  for (const r of Array.isArray(reports) ? reports : []) {
    const t = parseTime(r?.generatedAt)
    if (t === null) continue
    const s = r?.summary || {}
    const total = Number(s.total ?? (Array.isArray(r?.issues) ? r.issues.length : 0)) || 0
    const c = Number(s.critical) || 0
    const w = Number(s.warning) || 0
    const i = Number(s.info) || 0
    out.push({
      time: t,
      kind: 'inspection',
      color:
        c > 0
          ? 'var(--sev-critical-fg)'
          : w > 0
            ? 'var(--sev-warning-fg)'
            : total > 0
              ? 'var(--sev-info-fg)'
              : 'var(--st-success-fg)',
      title: total > 0 ? `巡检完成 · ${total} 项异常` : '巡检完成 · 无异常',
      detail: [c && `critical ×${c}`, w && `warning ×${w}`, i && `info ×${i}`]
        .filter(Boolean)
        .join(' · '),
    })
  }

  for (const g of Array.isArray(audits) ? audits : []) {
    const t = parseTime(g?.timestamp)
    if (t === null) continue
    const st = deriveRemediationStatus([g])
    if (!st) continue
    const p = g?.plan || {}
    const target = p.target || [p.namespace, p.resourceName].filter(Boolean).join('/')
    out.push({
      time: t,
      kind: 'executor',
      color: st.color,
      title: st.text,
      detail: [p.action, target].filter(Boolean).join(' · '),
    })
  }

  return out.sort((a, b) => b.time - a.time).slice(0, limit)
}

/* ---------- 取数编排（失败向上抛，错误态由页面呈现） ---------- */

// live 端点未在 API.* 封装（api.js 属共享基座不在本任务范围），此处按 request 同语义直取
async function getJSON(url) {
  const res = await fetch(url)
  if (!res.ok) {
    let detail = ''
    try {
      const body = await res.json()
      detail = body.error || ''
    } catch {
      /* 非 JSON 响应忽略 */
    }
    throw new Error(detail || `API Error: ${res.status} ${res.statusText}`)
  }
  return res.json()
}

async function mapLimit(items, limit, fn) {
  const out = new Array(items.length)
  let i = 0
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (i < items.length) {
      const idx = i++
      out[idx] = await fn(items[idx], idx)
    }
  })
  await Promise.all(workers)
  return out
}

/**
 * 集群健康行：list + 逐集群 health/stats（两者失败返回 null，按未知呈现）。
 * Ready 比例来自 live 节点实况（live/list + 逐节点 live/get 的 Ready condition）；
 * 探测失败只降级该行并携带 probeError，不伪造 Ready 数。
 */
export async function fetchClusterRows() {
  const data = await API.clusters.list()
  if (data && !Array.isArray(data.clusters)) throw new Error('集群接口返回数据缺失')
  const clusters = data?.clusters || []
  return mapLimit(clusters, 3, async (c) => {
    const [health, stats] = await Promise.all([
      API.clusters.health(c.name),
      API.clusters.stats(c.name),
    ])
    const row = {
      name: c.name,
      status: health?.status || c.status || 'unknown',
      nodes: stats?.stats?.nodes ?? null,
      pods: stats?.stats?.pods ?? null,
      ready: null,
      readyTotal: null,
      unknownNodes: 0,
      truncated: false,
      probeError: '',
    }
    try {
      const cn = encodeURIComponent(c.name)
      const list = await getJSON(`/api/v1/k8s/resources/live/list?kind=Node&limit=1000&cluster=${cn}`)
      const items = Array.isArray(list?.items) ? list.items : []
      const states = await mapLimit(items, 4, async (n) => {
        try {
          const d = await getJSON(
            `/api/v1/k8s/resources/live/get?kind=Node&cluster=${cn}&name=${encodeURIComponent(n.name)}`,
          )
          return nodeReady(d?.resource_define)
        } catch {
          return 'unknown'
        }
      })
      row.readyTotal = items.length
      row.ready = states.filter((s) => s === 'ready').length
      row.unknownNodes = states.filter((s) => s === 'unknown').length
      row.truncated = Number(list?.totalCount) > items.length
    } catch (e) {
      row.probeError = e?.message || '节点探测失败'
    }
    return row
  })
}
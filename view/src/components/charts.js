import { h } from 'vue'
import { Icon } from './icons.js'
import { EmptyState, StatusBadge } from './primitives.js'
import { SEV_COLOR } from '../utils/dashboard.js'

/* 仪表盘纯 SVG 图表。与 primitives.js 同约定：只用语义 token 上色，
   组件自身不出现色号；SVG 的 stroke/fill 直接写 var(--xxx)。
   布局尺寸全部流式（viewBox + width:100%），不写页面级死宽度。 */

const SEV_LABEL = { critical: 'critical', warning: 'warning', info: 'info', other: '其他' }

/** 严重度环图：data 为 aggregateSeverity 输出；空数据给空态而非假图 */
export const SeverityDonut = {
  name: 'SeverityDonut',
  props: { data: { type: Object, required: true } },
  setup(props) {
    return () => {
      const d = props.data
      if (!d || d.total === 0) {
        return h(EmptyState, {
          icon: 'check',
          title: '近 24h 无活跃告警',
          desc: d && d.resolved > 0 ? `窗口内 ${d.resolved} 条已恢复记录不计入` : '',
        })
      }
      const R = 54
      const C = 2 * Math.PI * R
      let offset = 0
      const segs = []
      const legend = []
      for (const key of ['critical', 'warning', 'info', 'other']) {
        const n = d[key]
        if (!n) continue
        const len = (n / d.total) * C
        segs.push(
          h('circle', {
            cx: 70,
            cy: 70,
            r: R,
            fill: 'none',
            stroke: SEV_COLOR[key],
            'stroke-width': 16,
            'stroke-dasharray': `${len} ${C - len}`,
            'stroke-dashoffset': -offset,
          }),
        )
        offset += len
        legend.push(
          h('span', { style: { display: 'inline-flex', alignItems: 'center', gap: '6px' } }, [
            h('i', {
              style: {
                width: '8px',
                height: '8px',
                borderRadius: '50%',
                background: SEV_COLOR[key],
                flexShrink: 0,
              },
            }),
            `${SEV_LABEL[key]} · ${n}`,
          ]),
        )
      }
      return h(
        'div',
        {
          style: {
            display: 'flex',
            gap: 'var(--sp-4)',
            alignItems: 'center',
            flexWrap: 'wrap',
          },
        },
        [
          h(
            'svg',
            {
              viewBox: '0 0 140 140',
              style: { width: 'min(140px, 40vw)', height: 'auto', flexShrink: 0 },
              role: 'img',
              'aria-label': `近 24h 活跃告警 ${d.total} 条`,
            },
            [
              h('g', { transform: 'rotate(-90 70 70)' }, segs),
              h(
                'text',
                {
                  x: 70,
                  y: 66,
                  'text-anchor': 'middle',
                  fill: 'var(--text-primary)',
                  'font-size': 24,
                  'font-weight': 650,
                },
                String(d.total),
              ),
              h(
                'text',
                { x: 70, y: 84, 'text-anchor': 'middle', fill: 'var(--text-muted)', 'font-size': 11 },
                '24h 活跃',
              ),
            ],
          ),
          h(
            'div',
            {
              style: {
                display: 'flex',
                flexDirection: 'column',
                gap: '6px',
                fontSize: 'var(--fs-200)',
                color: 'var(--text-secondary)',
                minWidth: 0,
              },
            },
            [
              ...legend,
              d.resolved > 0
                ? h('span', { style: { color: 'var(--text-muted)' } }, `已恢复 ${d.resolved} 条不计入`)
                : null,
            ],
          ),
        ],
      )
    }
  },
}

/** 每小时触发柱状图：buckets 为 hourlyBuckets 输出（零填充，轴完整） */
export const HourlyBars = {
  name: 'HourlyBars',
  props: { buckets: { type: Array, default: () => [] } },
  setup(props) {
    return () => {
      const bs = props.buckets
      if (!bs.length || bs.every((b) => b.count === 0)) {
        return h(EmptyState, { icon: 'check', title: '近 24h 无告警触发' })
      }
      const W = 480
      const BASE = 108
      const TOP = 10
      const max = Math.max(...bs.map((b) => b.count))
      const step = W / bs.length
      const bw = Math.max(2, step - 4)
      const color = (n) =>
        n >= 4 ? 'var(--sev-critical-fg)' : n >= 2 ? 'var(--sev-warning-fg)' : 'var(--chart-1)'
      const hour = (t) => `${String(new Date(t).getHours()).padStart(2, '0')}:00`
      const bars = bs.map((b, i) => {
        const bh = b.count === 0 ? 0 : Math.max(2, (b.count / max) * (BASE - TOP))
        return h(
          'rect',
          {
            x: i * step + (step - bw) / 2,
            y: BASE - bh,
            width: bw,
            height: bh,
            rx: 1.5,
            fill: color(b.count),
            opacity: b.count === 0 ? 0 : 0.9,
          },
          [h('title', null, `${hour(b.t)} 触发 ${b.count} 条`)],
        )
      })
      const labels = bs
        .filter((_, i) => i % 4 === 0)
        .map((b) =>
          h(
            'text',
            {
              x: ((b.t - bs[0].t) / 3600e3) * step + step / 2,
              y: 124,
              'text-anchor': 'middle',
              fill: 'var(--text-muted)',
              'font-size': 9,
            },
            hour(b.t),
          ),
        )
      return h(
        'svg',
        {
          viewBox: `0 0 ${W} 130`,
          style: { width: '100%', height: 'auto', display: 'block' },
          role: 'img',
          'aria-label': `近 24h 每小时告警触发数，峰值 ${max}`,
        },
        [
          h('line', { x1: 0, y1: BASE, x2: W, y2: BASE, stroke: 'var(--border-default)', 'stroke-width': 1 }),
          ...[70, 30].map((y) =>
            h('line', {
              x1: 0,
              y1: y,
              x2: W,
              y2: y,
              stroke: 'var(--border-subtle)',
              'stroke-width': 1,
              'stroke-dasharray': '3 4',
            }),
          ),
          h(
            'text',
            { x: 2, y: TOP + 2, fill: 'var(--text-muted)', 'font-size': 9 },
            String(max),
          ),
          ...bars,
          ...labels,
        ],
      )
    }
  },
}

const CLUSTER_SEV = { healthy: 'pass', unhealthy: 'critical' }
const CLUSTER_LABEL = { healthy: '健康', unhealthy: '异常', unknown: '未知' }

/** 集群健康：Ready 比例条 + 健康徽标；探测失败的行明示失败，不画假比例 */
export const ClusterHealth = {
  name: 'ClusterHealth',
  props: { rows: { type: Array, default: () => [] } },
  setup(props) {
    return () => {
      if (!props.rows.length) {
        return h(EmptyState, { icon: 'cluster', title: '未配置集群' })
      }
      return h(
        'div',
        { style: { display: 'flex', flexDirection: 'column', gap: 'var(--sp-3)' } },
        props.rows.map((r) => {
          const probed = r.readyTotal !== null && r.readyTotal > 0
          const allReady = probed && r.ready === r.readyTotal && r.unknownNodes === 0
          const barColor = allReady ? 'var(--st-success-fg)' : 'var(--st-warning-fg)'
          const pct = probed ? (r.ready / r.readyTotal) * 100 : 0
          const notes = []
          if (r.probeError) notes.push(`节点探测失败：${r.probeError}`)
          if (r.unknownNodes > 0) notes.push(`${r.unknownNodes} 个节点状态未知`)
          if (r.truncated) notes.push('节点列表被截断，比例仅覆盖已探测部分')
          if (r.readyTotal === 0) notes.push('集群无节点')
          return h('div', { key: r.name, style: { minWidth: 0 } }, [
            h(
              'div',
              { style: { display: 'flex', alignItems: 'center', gap: 'var(--sp-3)', minWidth: 0 } },
              [
                h(
                  'span',
                  {
                    style: {
                      flex: '0 1 auto',
                      minWidth: 0,
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                      color: 'var(--text-primary)',
                      fontWeight: 600,
                      fontSize: 'var(--fs-300)',
                    },
                    title: r.name,
                  },
                  r.name,
                ),
                h(StatusBadge, {
                  sev: CLUSTER_SEV[r.status] || 'pending',
                  text: CLUSTER_LABEL[r.status] || r.status,
                  dot: true,
                }),
                probed
                  ? h('div', { class: 'm-bar', style: { flex: 1, minWidth: '40px' } }, [
                      h('div', {
                        class: 'm-bar-seg',
                        style: { width: `${pct}%`, background: barColor },
                      }),
                    ])
                  : h('span', { style: { flex: 1 } }),
                h(
                  'span',
                  {
                    style: {
                      flexShrink: 0,
                      fontVariantNumeric: 'tabular-nums',
                      fontSize: 'var(--fs-200)',
                      color: 'var(--text-secondary)',
                    },
                  },
                  probed ? `Ready ${r.ready}/${r.readyTotal}` : 'Ready —',
                ),
              ],
            ),
            h(
              'div',
              {
                style: {
                  marginTop: '2px',
                  fontSize: 'var(--fs-200)',
                  color: r.probeError ? 'var(--st-warning-fg)' : 'var(--text-muted)',
                },
              },
              [
                r.nodes !== null ? `节点 ${r.nodes}` : null,
                r.pods !== null ? `Pod ${r.pods}` : null,
                ...notes,
              ]
                .filter(Boolean)
                .join(' · ') || '统计不可用',
            ),
          ])
        }),
      )
    }
  },
}

/** 事件时间线：mergeEvents 输出（已倒序截断） */
export const EventTimeline = {
  name: 'EventTimeline',
  props: { events: { type: Array, default: () => [] } },
  setup(props) {
    return () => {
      if (!props.events.length) {
        return h(EmptyState, { icon: 'history', title: '暂无事件', desc: '窗口内没有告警、巡检或执行记录' })
      }
      const now = new Date()
      const fmt = (t) => {
        const d = new Date(t)
        const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
        const sameDay =
          d.getFullYear() === now.getFullYear() &&
          d.getMonth() === now.getMonth() &&
          d.getDate() === now.getDate()
        return sameDay ? hm : `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${hm}`
      }
      return h(
        'ul',
        { style: { listStyle: 'none', margin: 0, padding: 0 } },
        props.events.map((e, i) =>
          h(
            'li',
            {
              key: `${e.kind}-${e.time}-${i}`,
              style: {
                display: 'flex',
                alignItems: 'baseline',
                gap: 'var(--sp-3)',
                padding: '7px 0',
                borderBottom: i < props.events.length - 1 ? '1px solid var(--border-subtle)' : 'none',
                fontSize: 'var(--fs-300)',
                minWidth: 0,
              },
            },
            [
              h(
                'span',
                {
                  style: {
                    flexShrink: 0,
                    fontVariantNumeric: 'tabular-nums',
                    color: 'var(--text-muted)',
                    fontSize: 'var(--fs-200)',
                  },
                },
                fmt(e.time),
              ),
              h('i', {
                style: {
                  flexShrink: 0,
                  width: '8px',
                  height: '8px',
                  borderRadius: '50%',
                  background: e.color,
                  alignSelf: 'center',
                },
              }),
              h('div', { style: { minWidth: 0 } }, [
                h('span', { style: { color: 'var(--text-primary)', fontWeight: 600 } }, e.title),
                e.detail
                  ? h(
                      'span',
                      {
                        style: {
                          marginLeft: 'var(--sp-2)',
                          color: 'var(--text-muted)',
                          fontSize: 'var(--fs-200)',
                          wordBreak: 'break-all',
                        },
                      },
                      e.detail,
                    )
                  : null,
              ]),
            ],
          ),
        ),
      )
    }
  },
}

/** 带迷你曲线的统计卡：结构复用 .m-stat-card 既有类，仅插入 spark SVG。
   spark 必须是真实历史序列；不足 2 个点不画线（不造曲线）。 */
export const SparkStatCard = {
  name: 'SparkStatCard',
  props: {
    title: { type: String, default: '' },
    value: { type: [String, Number], default: '' },
    tone: { type: String, default: 'neutral' },
    icon: { type: String, default: '' },
    hint: { type: String, default: '' },
    spark: { type: Array, default: () => [] },
    color: { type: String, default: 'var(--accent)' },
  },
  setup(props) {
    return () => {
      const vals = props.spark
      let spark = null
      if (vals.length >= 2) {
        const W = 120
        const H = 28
        const max = Math.max(...vals, 1)
        const pts = vals.map((v, i) => {
          const x = (i / (vals.length - 1)) * W
          const y = H - 2 - (v / max) * (H - 6)
          return `${x.toFixed(1)},${y.toFixed(1)}`
        })
        spark = h(
          'svg',
          {
            viewBox: `0 0 ${W} ${H}`,
            preserveAspectRatio: 'none',
            style: { width: '100%', height: '28px', display: 'block', marginTop: '4px' },
            'aria-hidden': 'true',
          },
          [
            h('polygon', {
              points: `0,${H} ${pts.join(' ')} ${W},${H}`,
              fill: props.color,
              opacity: 0.12,
            }),
            h('polyline', {
              points: pts.join(' '),
              fill: 'none',
              stroke: props.color,
              'stroke-width': 1.6,
              'vector-effect': 'non-scaling-stroke',
            }),
          ],
        )
      }
      return h('div', { class: 'm-stat-card', 'data-tone': props.tone }, [
        h('div', { class: 'm-stat-card-text', style: { flex: 1 } }, [
          h('span', { class: 'm-stat-card-title' }, props.title),
          h('span', { class: 'm-stat-card-value' }, String(props.value ?? '—')),
          spark,
          props.hint ? h('span', { class: 'm-stat-card-hint' }, props.hint) : null,
        ]),
        props.icon
          ? h('span', { class: 'm-stat-card-icon' }, [h(Icon, { name: props.icon, size: 20 })])
          : null,
      ])
    }
  },
}
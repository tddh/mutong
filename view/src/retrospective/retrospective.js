import { createApp, ref, h, onMounted } from 'vue'
import { NavBar } from '../components/SharedComponents.js'
import {
  PageHeader,
  Panel,
  StatusBadge,
  Skeleton,
  EmptyState,
  MBtn,
} from '../components/primitives.js'
import { DataTable } from '../components/DataTable.js'
import { API } from '../utils/api.js'
import '../styles/common.css'
import './retrospective.css'

/* 复盘分析 = 五面板叙事（效果图 artifacts/ui-samples/retrospective.html，2026-12-10 重建）：
   元信息条 + 事件时间线 / 根因分析 / 影响面（左 2）+ 行动项 / 经验教训（右 1）。
   数据全部来自现有 API：timeline / causal-chain / postmortem（GET 生成、/text 导出），
   不新增后端。旧版 2700 行 h() 长卷（G6 业务拓扑/因果图、日志、看板）整体删除；
   编辑与版本对照在「历史复盘」页（retrospective-history），本页只读叙事 + 入口跳转。
   三态：加载=骨架屏、空=EmptyState 带出口、错误=error-banner+重试（回调按错误来源分流）。 */

const SEV_TONES = {
  critical: 'critical',
  error: 'error',
  high: 'critical',
  warning: 'warning',
  medium: 'warning',
  info: 'info',
  low: 'pass',
  pass: 'pass',
}

const STATUS_META = {
  completed: { sev: 'pass', text: '完成' },
  done: { sev: 'pass', text: '完成' },
  in_progress: { sev: 'info', text: '进行中' },
  doing: { sev: 'info', text: '进行中' },
  pending: { sev: 'pending', text: '待开始' },
  todo: { sev: 'pending', text: '待开始' },
}

const EVENT_LABELS = {
  alert_triggered: '告警触发',
  alert_fired: '告警触发',
  diagnosis_started: 'AI 诊断启动',
  diagnosis_completed: '诊断完成',
  root_cause_identified: '根因定位',
  remediation_executed: '止血执行',
  execution: '止血执行',
  resolved: '恢复验证',
  alert_resolved: '恢复验证',
  postmortem_generated: '复盘完成',
}

function tone(sev) {
  return SEV_TONES[(sev || '').toLowerCase()] || 'info'
}

function fmtClock(ts) {
  if (!ts) return '—'
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return '—'
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
}

// EditableField：人工修正值优先，回退 AI 原始值
function editableText(field) {
  if (!field) return ''
  return (field.final && field.final.trim()) || field.ai_generated || ''
}

function eventLabel(ev) {
  return EVENT_LABELS[ev.event_type] || ev.event_type || '事件'
}

// 已指派 = owner 非空（纯空白不算），标题徽标口径（沿用旧页契约）
function assignedCount(items) {
  return (items || []).filter((i) => i.owner && i.owner.trim()).length
}

function assignedBadge(items) {
  return h(
    'span',
    { class: 'm-panel-hint' },
    `${assignedCount(items)} 条已指派`,
  )
}

/* ---------- 面板构件 ---------- */

function metaItem(label, valueNode) {
  return h('div', { class: 'retro-meta-item' }, [
    h('div', { class: 'retro-meta-k' }, label),
    h('div', { class: 'retro-meta-v' }, valueNode ?? '—'),
  ])
}

function timelinePanel(events) {
  return h(Panel, { title: '事件时间线', hint: '检测 → 诊断 → 止血 → 恢复 → 复盘' }, {
    default: () =>
      events.length === 0
        ? h(EmptyState, { icon: 'clock', title: '暂无时间线', desc: '该指纹下还没有事件记录。' })
        : h(
            'ul',
            { class: 'retro-timeline' },
            events.map((ev, i) =>
              h('li', { key: i, 'data-tone': tone(ev.severity) }, [
                h('span', { class: 'retro-tt' }, fmtClock(ev.timestamp)),
                h('b', null, eventLabel(ev)),
                ev.description ? h('span', { class: 'retro-sub' }, ` · ${ev.description}`) : null,
                ev.resource ? h('span', { class: 'retro-sub' }, `（${ev.resource}）`) : null,
              ]),
            ),
          ),
  })
}

function infoRow(k, v) {
  return h('tr', { class: 'm-info-row' }, [
    h('td', { class: 'm-info-k' }, k),
    h('td', { class: 'm-info-v' }, v || '—'),
  ])
}

function rootCausePanel(r, causal) {
  const rows = []
  const rc = editableText(r?.root_cause) || causal?.root_cause || ''
  if (rc) rows.push(infoRow('根本原因', rc))
  // 因果链首环作为直接原因（cause→effect 中离告警最近的一环）
  const first = causal?.links?.[0]
  if (first) rows.push(infoRow('直接原因', `${first.cause} → ${first.effect}`))
  const resolution = editableText(r?.resolution)
  if (resolution) rows.push(infoRow('解决措施', resolution))
  if (r?.detection_method) rows.push(infoRow('检测方式', r.detection_method))
  if (causal?.links?.length > 1) {
    rows.push(
      infoRow(
        '传导路径',
        causal.links.map((l) => `${l.cause} → ${l.effect}`).join('；'),
      ),
    )
  }
  return h(Panel, { title: '根因分析' }, {
    default: () =>
      rows.length === 0
        ? h(EmptyState, { icon: 'search', title: '暂无根因结论', desc: '生成复盘报告或完成 AI 诊断后此处给出根因与传导路径。' })
        : h('table', { class: 'm-info-tbl' }, [h('tbody', null, rows)]),
  })
}

function barRow(label, count, max, toneName) {
  const pct = max > 0 ? Math.max(4, Math.round((count / max) * 100)) : 0
  return h('div', { class: 'retro-bar-row' }, [
    h('span', { class: 'retro-bar-label' }, label),
    h('span', { class: 'm-bar' }, [
      h('span', {
        class: ['m-bar-seg', 'retro-bar-seg'],
        'data-tone': toneName,
        style: { width: `${count > 0 ? pct : 0}%` },
      }),
    ]),
    h('span', { class: 'retro-bar-value' }, String(count)),
  ])
}

function impactPanel(r) {
  const ia = r?.impact_assessment
  const alerts = r?.related_alerts?.length || 0
  const resources = ia?.affected_resources?.length || r?.impacted_services?.length || 0
  const direct = ia?.direct_impact?.length || 0
  const indirect = ia?.indirect_impact?.length || 0
  const max = Math.max(alerts, resources, direct + indirect, 1)
  const impactText = r?.causal_chain?.impact || ia?.severity || ''
  return h(Panel, { title: '影响面', hint: '事件窗口内' }, {
    default: () =>
      h('div', null, [
        barRow('关联告警', alerts, max, 'danger'),
        barRow('受影响资源', resources, max, 'warning'),
        barRow('直接/间接', direct + indirect, max, 'accent'),
        impactText
          ? h('p', { class: 'm-panel-hint', style: { marginTop: 'var(--sp-2)' } }, `业务影响：${impactText}`)
          : null,
      ]),
  })
}

function actionItemsPanel(r, onEditHistory) {
  const items = r?.action_items || []
  const columns = [
    {
      key: 'description',
      title: '事项',
      render: (row) =>
        h('div', null, [
          h('div', null, row.description || '—'),
          h('div', { class: 'retro-owner-sub' }, `负责人：${(row.owner && row.owner.trim()) || '-'}`),
        ]),
    },
    { key: 'due_date', title: '期限', width: '84px', nowrap: true, render: (row) => row.due_date || '-' },
    {
      key: 'status',
      title: '状态',
      width: '84px',
      render: (row) => {
        const m = STATUS_META[(row.status || '').toLowerCase()] || { sev: 'pending', text: row.status || '待开始' }
        return h(StatusBadge, { sev: m.sev, text: m.text })
      },
    },
  ]
  return h(Panel, { title: '行动项', hint: `${items.length} 条`, flush: true }, {
    actions: () => [
      assignedBadge(items),
      h(MBtn, { variant: 'text', size: 'sm', onClick: onEditHistory }, { default: () => '去编辑' }),
    ],
    default: () =>
      h(DataTable, {
        columns,
        rows: items,
        keyOf: (row, i) => `${row.description}-${i}`,
        emptyTitle: '暂无改进项',
        emptyDesc: '生成复盘报告后由 AI 提取，可在历史复盘页人工补充。',
      }),
  })
}

function lessonsPanel(r) {
  const lessons = r?.lessons_learned || []
  const well = r?.what_went_well || []
  return h(Panel, { title: '经验教训' }, {
    default: () =>
      lessons.length === 0 && well.length === 0
        ? h(EmptyState, { icon: 'report', title: '暂无经验沉淀', desc: '复盘报告生成后此处汇总教训与做得好的点。' })
        : h('div', null, [
            lessons.length
              ? h('ul', { class: 'retro-lessons' }, lessons.map((t, i) => h('li', { key: i }, t)))
              : null,
            well.length
              ? h('div', { style: { marginTop: 'var(--sp-3)' } }, [
                  h('div', { class: 'm-panel-hint', style: { marginBottom: 'var(--sp-2)' } }, '做得好的'),
                  h('ul', { class: 'retro-lessons' }, well.map((t, i) => h('li', { key: `w${i}` }, t))),
                ])
              : null,
          ]),
  })
}

/* ---------- 页面 ---------- */

createApp({
  components: { NavBar },
  setup() {
    const fingerprint = ref('')
    const loading = ref(false)
    const generating = ref(false)
    const error = ref(null)
    const timeline = ref([])
    const causalChain = ref(null)
    const postmortem = ref(null)

    const loadAnalysis = async () => {
      const fp = fingerprint.value.trim()
      if (!fp) {
        error.value = '请输入告警指纹'
        return
      }
      loading.value = true
      error.value = null
      postmortem.value = null
      try {
        const [tl, cc] = await Promise.all([
          API.retrospective.timeline(fp),
          API.retrospective.causalChain(fp),
        ])
        timeline.value = Array.isArray(tl) ? tl : []
        causalChain.value = cc || null
        // 已有沉淀报告则直接带出（GET 同路径不触发重新生成；404/空忽略）
        try {
          const stored = await API.retrospective.history(fp)
          const json = stored?.report_json
          if (json) postmortem.value = typeof json === 'string' ? JSON.parse(json) : json
        } catch {
          /* 无历史报告：留给「生成复盘报告」 */
        }
      } catch (e) {
        error.value = '加载分析数据失败: ' + (e.message || '未知错误')
        timeline.value = []
        causalChain.value = null
      } finally {
        loading.value = false
      }
    }

    const generatePostmortem = async () => {
      const fp = fingerprint.value.trim()
      if (!fp) {
        error.value = '请输入告警指纹'
        return
      }
      generating.value = true
      error.value = null
      try {
        postmortem.value = await API.retrospective.postmortem(fp)
      } catch (e) {
        error.value = '生成复盘报告失败: ' + (e.message || '未知错误')
        postmortem.value = null
      } finally {
        generating.value = false
      }
    }

    const exportMarkdown = async () => {
      const fp = fingerprint.value.trim()
      if (!fp) return
      try {
        const text = await API.retrospective.postmortemText(fp)
        if (text) {
          const blob = new Blob([text], { type: 'text/markdown;charset=utf-8' })
          const url = URL.createObjectURL(blob)
          const a = document.createElement('a')
          a.href = url
          a.download = `postmortem_${fp.slice(0, 16)}.md`
          a.click()
          URL.revokeObjectURL(url)
        }
      } catch (e) {
        error.value = '导出报告失败: ' + (e.message || '未知错误')
      }
    }

    const gotoAlerts = () => {
      window.location.href = '/view/alerts/index.html'
    }
    const gotoHistory = () => {
      window.location.href = '/view/retrospective-history/index.html'
    }
    const retry = () => {
      if ((error.value || '').startsWith('生成复盘报告失败')) generatePostmortem()
      else loadAnalysis()
    }

    onMounted(() => {
      // 告警/诊断页跳转惯例：?alert_fingerprint= 直达分析
      const fp = new URLSearchParams(window.location.search).get('alert_fingerprint')
      if (fp) {
        fingerprint.value = fp
        loadAnalysis()
      }
    })

    return {
      fingerprint,
      loading,
      generating,
      error,
      timeline,
      causalChain,
      postmortem,
      loadAnalysis,
      generatePostmortem,
      exportMarkdown,
      gotoAlerts,
      gotoHistory,
      retry,
    }
  },
  render() {
    const r = this.postmortem
    const hasAnalysis = this.timeline.length > 0 || this.causalChain
    const events = r?.timeline?.length ? r.timeline : this.timeline
    // 已解决按真实信号判定：解决措施非空，或末事件为恢复/复盘类；
    // 仅「报告已生成」不代表事件闭环（进行中的事件也能先生成报告）
    const lastType = (events[events.length - 1]?.event_type || '').toLowerCase()
    const resolved =
      !!editableText(r?.resolution) ||
      ['resolved', 'alert_resolved', 'postmortem_generated'].includes(lastType)
    const title = r?.incident_title
      ? `复盘分析 · ${r.incident_title}`
      : '复盘分析'

    return h('div', { class: 'retrospective-page m-page-root' }, [
      h(NavBar),
      h('main', { class: 'container' }, [
        h(PageHeader, {
          title,
          desc: r
            ? `${r.severity || '—'} · ${fmtClock(r.start_time)} 起 · 指纹 ${this.fingerprint.trim()}`
            : '按告警指纹回放事件全程：时间线、根因、影响面、行动项与经验教训',
        }, {
          actions: () => [
            h(MBtn, { size: 'sm', onClick: this.gotoAlerts }, { default: () => '关联告警' }),
            h(MBtn, { size: 'sm', onClick: this.gotoHistory }, { default: () => '历史复盘' }),
            h(MBtn, {
              size: 'sm',
              disabled: !this.fingerprint.trim(),
              onClick: this.exportMarkdown,
            }, { default: () => '导出报告' }),
          ],
        }),

        // 指纹输入
        h('div', { class: 'retro-fp-form' }, [
          h('input', {
            class: 'm-input',
            type: 'text',
            placeholder: '输入告警指纹 (fingerprint) 开始分析…',
            value: this.fingerprint,
            'aria-label': '告警指纹',
            onInput: (e) => { this.fingerprint = e.target.value },
            onKeydown: (e) => { if (e.key === 'Enter') this.loadAnalysis() },
          }),
          h(MBtn, {
            variant: 'primary',
            loading: this.loading,
            onClick: this.loadAnalysis,
          }, { default: () => '开始分析' }),
          h(MBtn, {
            loading: this.generating,
            disabled: !this.fingerprint.trim(),
            onClick: this.generatePostmortem,
          }, { default: () => '生成复盘报告' }),
        ]),

        // 错误态：error-banner + 重试（回调按错误来源分流）
        this.error
          ? h('div', { class: 'error-banner', role: 'alert' }, [
              h('span', null, this.error),
              this.fingerprint.trim()
                ? h(MBtn, { variant: 'danger', size: 'sm', icon: 'refresh', onClick: this.retry }, { default: () => '重试' })
                : null,
            ])
          : null,

        // 加载态：骨架屏
        this.loading || this.generating
          ? h('div', { class: 'card' }, [h(Skeleton, { kind: 'text', rows: 4 })])
          : null,

        // 空态：查询成功但无任何数据
        !this.loading && !this.generating && !this.error &&
        this.fingerprint.trim() && !hasAnalysis && !r
          ? h('div', { class: 'card' }, [
              h(EmptyState, {
                icon: 'history',
                title: '暂无复盘数据',
                desc: '该告警指纹下还没有事件时间线与因果链数据。请先在告警页触发一次 AI 诊断沉淀数据，或核对指纹后重新分析。',
              }, {
                default: () => h(MBtn, { size: 'sm', onClick: this.gotoAlerts }, { default: () => '去告警页' }),
              }),
            ])
          : null,

        // 初始引导：未输入指纹
        !this.fingerprint.trim() && !this.loading && !this.error
          ? h('div', { class: 'card' }, [
              h(EmptyState, {
                icon: 'report',
                title: '从一条告警开始复盘',
                desc: '输入告警指纹（告警页详情可复制），或从「历史复盘」挑一份已沉淀的报告。',
              }, {
                default: () => h(MBtn, { size: 'sm', onClick: this.gotoHistory }, { default: () => '浏览历史复盘' }),
              }),
            ])
          : null,

        // 主体：元信息 + 五面板
        !this.loading && !this.generating && (hasAnalysis || r)
          ? h('div', null, [
              h('div', { class: 'retro-meta' }, [
                metaItem('事件等级', h(StatusBadge, {
                  sev: tone(r?.severity),
                  text: r?.severity || '—',
                })),
                metaItem('持续时长', r?.duration || '—'),
                metaItem('检测方式', r?.detection_method || '—'),
                metaItem('MTTD', r?.mttd || '—'),
                metaItem('状态', h(StatusBadge, {
                  sev: resolved ? 'pass' : 'info',
                  text: resolved ? '已解决' : '分析中',
                })),
              ]),
              h('div', { class: 'retro-grid' }, [
                h('div', { class: 'retro-col' }, [
                  timelinePanel(events),
                  rootCausePanel(r, this.causalChain),
                  impactPanel(r),
                ]),
                h('div', { class: 'retro-col' }, [
                  r
                    ? actionItemsPanel(r, this.gotoHistory)
                    : h(Panel, { title: '行动项' }, {
                        default: () => h('div', { class: 'retro-cta' }, [
                          h('p', { class: 'retro-cta-desc' }, '生成复盘报告后，AI 会提取行动项与经验教训；也可在历史复盘页人工补充。'),
                          h(MBtn, {
                            variant: 'primary',
                            size: 'sm',
                            loading: this.generating,
                            onClick: this.generatePostmortem,
                          }, { default: () => '生成复盘报告' }),
                        ]),
                      }),
                  r
                    ? lessonsPanel(r)
                    : h(Panel, { title: '经验教训' }, {
                        default: () => h(EmptyState, { icon: 'report', title: '待复盘沉淀', desc: '报告生成后此处汇总教训。' }),
                      }),
                ]),
              ]),
            ])
          : null,
      ]),
    ])
  },
}).mount('#app')
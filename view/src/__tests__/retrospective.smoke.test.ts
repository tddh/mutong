import { describe, it, expect, vi, beforeEach } from 'vitest'

/* 复盘页（五面板叙事重建版）契约：
   1) 行动项「N 条已指派」= owner 非空行数（纯空白不算）；
   2) 三态：加载=骨架屏、空=EmptyState 带出口、错误=重试回调按来源分流；
   3) 五面板：时间线/根因/影响面/行动项/经验教训由 postmortem+timeline+causal 数据驱动；
   4) ?alert_fingerprint= 直达自动分析。整页真实挂载。 */

const FP = 'fp-test-001'

const ITEMS = [
  { description: '加监控', owner: '张三', priority: 'high', status: 'completed', due_date: '2026-12-12' },
  { description: '改配置', owner: '  ', priority: 'low', status: 'in_progress' },
  { description: '写文档', owner: '', priority: 'medium', status: 'pending' },
  { description: '扩容', owner: '李四', priority: 'medium', status: 'pending' },
  { description: '无主项', priority: 'low' },
]

const REPORT = {
  incident_title: 'Nebula 内存超限',
  severity: 'critical',
  duration: '47 min',
  detection_method: 'vmalert 阈值',
  mttd: '4 min',
  start_time: '2026-12-07T15:02:00+08:00',
  timeline: [
    { timestamp: '2026-12-07T15:02:00+08:00', event_type: 'alert_triggered', description: '内存超阈值', severity: 'critical', resource: 'nebula-graphd-0' },
    { timestamp: '2026-12-07T15:35:00+08:00', event_type: 'resolved', description: '水位回落', severity: 'pass' },
  ],
  root_cause: { ai_generated: 'AI 原始根因', final: '共享库未按业务隔离内存配额' },
  resolution: { ai_generated: '', final: '调整内存上限并审批留痕' },
  lessons_learned: ['共享存储必须按业务隔离配额', '告警要覆盖库级水位'],
  what_went_well: ['executor 审批链路生效'],
  action_items: ITEMS,
  related_alerts: ['a1', 'a2', 'a3'],
  impacted_services: ['svc-a', 'svc-b'],
  causal_chain: { root_cause: '共享库混写', impact: '拓扑查询延迟上升', links: [] },
}

const TIMELINE = [
  { timestamp: '2026-12-07T15:02:00+08:00', event_type: 'alert_triggered', description: '内存超阈值', severity: 'critical' },
]
const CAUSAL = {
  root_cause: '共享图库多业务混写',
  impact: '查询延迟上升',
  links: [{ cause: '批量写入', effect: '内存挤占', confidence: 0.9, evidence: [] }],
}

let fetchCalls

function stubFetch({ timeline = [], causal = null, postmortem = null, history = null, fail = null } = {}) {
  fetchCalls = []
  globalThis.fetch = vi.fn(async (url) => {
    fetchCalls.push(String(url))
    if (String(url).includes('/api/auth/')) {
      return new Response('{}', { headers: { 'Content-Type': 'application/json' } })
    }
    if (fail && String(url).includes(fail)) {
      return new Response(JSON.stringify({ error: '后端不可用' }), {
        status: 500,
        headers: { 'Content-Type': 'application/json' },
      })
    }
    const body = String(url).includes('/timeline/')
      ? timeline
      : String(url).includes('/causal-chain/')
        ? causal
        : String(url).includes('/history/')
          ? history
          : String(url).includes('/postmortem/')
            ? postmortem
            : {}
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  })
}

async function mountPage() {
  vi.resetModules()
  document.body.innerHTML = '<div id="app"></div>'
  await import('../retrospective/retrospective.js')
  await vi.waitFor(() => expect(document.querySelector('.retrospective-page')).toBeTruthy(), {
    timeout: 3000,
  })
  return document.querySelector('#app').__vue_app__._instance.proxy
}

beforeEach(() => {
  sessionStorage.clear()
  window.history.replaceState(null, '', '/view/retrospective/index.html')
  stubFetch()
})

describe('五面板叙事', () => {
  it('报告驱动：五个面板标题齐全，根因取人工修正值优先', async () => {
    stubFetch({ timeline: TIMELINE, causal: CAUSAL, postmortem: REPORT })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const titles = [...document.querySelectorAll('.m-panel-title')].map((el) => el.textContent)
    for (const t of ['事件时间线', '根因分析', '影响面', '行动项', '经验教训']) {
      expect(titles, `缺少面板 ${t}`).toContain(t)
    }
    const body = document.body.textContent
    expect(body).toContain('共享库未按业务隔离内存配额') // final 优先
    expect(body).not.toContain('AI 原始根因')
    expect(body).toContain('共享存储必须按业务隔离配额')
    expect(body).toContain('executor 审批链路生效')
    expect(body).toContain('Nebula 内存超限') // 页头带事件名
    // 时间线走报告的 timeline（2 条），事件类型翻译为中文
    expect(document.querySelectorAll('.retro-timeline li').length).toBe(2)
    expect(body).toContain('告警触发')
    expect(body).toContain('恢复验证')
    // 影响面计数来自 related_alerts / impacted_services
    const values = [...document.querySelectorAll('.retro-bar-value')].map((el) => el.textContent)
    expect(values).toEqual(['3', '2', '0'])
  })

  it('状态徽标按真实信号：报告已生成但无解决措施且末事件未恢复 → 分析中', async () => {
    stubFetch({
      postmortem: {
        ...REPORT,
        resolution: { ai_generated: '', final: '' },
        timeline: [REPORT.timeline[0]], // 仅告警触发，无恢复事件
      },
    })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const meta = [...document.querySelectorAll('.retro-meta-item')].find((el) =>
      el.textContent.includes('状态'),
    )
    expect(meta.textContent).toContain('分析中')
    expect(meta.textContent).not.toContain('已解决')
  })

  it('无报告时：时间线/根因走分析数据，行动项给生成引导', async () => {
    stubFetch({ timeline: TIMELINE, causal: CAUSAL })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.loadAnalysis()
    await vm.$nextTick()

    expect(document.querySelectorAll('.retro-timeline li').length).toBe(1)
    expect(document.body.textContent).toContain('批量写入 → 内存挤占') // 因果链首环 = 直接原因
    expect(document.body.textContent).toContain('生成复盘报告后')
    expect(document.querySelector('.m-empty')).toBeTruthy() // 经验教训空态
  })

  it('行动项状态徽标与期限渲染；负责人空白显示 -', async () => {
    stubFetch({ postmortem: REPORT })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const rows = [...document.querySelectorAll('.m-tbl tbody tr')]
    expect(rows.length).toBe(5)
    expect(rows[0].textContent).toContain('完成')
    expect(rows[1].textContent).toContain('进行中')
    expect(rows[2].textContent).toContain('待开始')
    expect(rows[0].textContent).toContain('2026-12-12')
    expect(rows[1].textContent).toContain('负责人：-')
  })

  it('?alert_fingerprint= 直达自动分析', async () => {
    stubFetch({ timeline: TIMELINE, causal: CAUSAL })
    window.history.replaceState(null, '', `/view/retrospective/index.html?alert_fingerprint=${FP}`)
    await mountPage()
    await vi.waitFor(() =>
      expect(fetchCalls.filter((u) => u.includes('/timeline/')).length).toBe(1),
    )
    expect(fetchCalls.some((u) => u.includes(encodeURIComponent(FP)))).toBe(true)
  })
})

describe('行动项「N 条已指派」计数', () => {
  it('徽标计数等于 owner 非空行数（纯空白不算）', async () => {
    stubFetch({ postmortem: REPORT })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const badge = [...document.querySelectorAll('.m-panel-hint')].find((el) =>
      el.textContent.includes('条已指派'),
    )
    expect(badge).toBeTruthy()
    expect(badge.textContent).toBe('2 条已指派')
  })

  it('全部未指派时显示「0 条已指派」；空列表渲染表格空态', async () => {
    stubFetch({ postmortem: { ...REPORT, action_items: [] } })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const badge = [...document.querySelectorAll('.m-panel-hint')].find((el) =>
      el.textContent.includes('条已指派'),
    )
    expect(badge.textContent).toBe('0 条已指派')
    expect(document.body.textContent).toContain('暂无改进项')
  })
})

describe('复盘页三态', () => {
  it('加载态：分析请求挂起时渲染 4 行文本骨架屏', async () => {
    const { promise: gate, resolve: release } = Promise.withResolvers()
    stubFetch()
    const base = globalThis.fetch
    globalThis.fetch = vi.fn(async (url, opts) => {
      if (String(url).includes('/timeline/')) await gate
      return base(url, opts)
    })
    const vm = await mountPage()
    vm.fingerprint = FP
    const pending = vm.loadAnalysis()
    await vm.$nextTick()

    const sk = document.querySelector('.m-skeleton')
    expect(sk).toBeTruthy()
    expect(sk.querySelectorAll('.m-skeleton-bar').length).toBe(4)

    release()
    await pending
    await vm.$nextTick()
    expect(document.querySelector('.m-skeleton')).toBeFalsy()
  })

  it('空态：查询成功但无数据 → EmptyState 带「去告警页」出口', async () => {
    stubFetch()
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.loadAnalysis()
    await vm.$nextTick()

    expect(document.body.textContent).toContain('暂无复盘数据')
    const exit = [...document.querySelectorAll('.m-btn')].find((b) =>
      b.textContent.includes('去告警页'),
    )
    expect(exit).toBeTruthy()
  })

  it('错误态：分析失败 → 重试回调 loadAnalysis（重拉 timeline）', async () => {
    stubFetch({ fail: '/timeline/' })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.loadAnalysis()
    await vm.$nextTick()

    expect(document.body.textContent).toContain('加载分析数据失败')
    const retry = [...document.querySelectorAll('.m-btn')].find((b) =>
      b.textContent.includes('重试'),
    )
    expect(retry).toBeTruthy()

    const before = fetchCalls.filter((u) => u.includes('/timeline/')).length
    retry.click()
    await vi.waitFor(() =>
      expect(fetchCalls.filter((u) => u.includes('/timeline/')).length).toBe(before + 1),
    )
  })

  it('错误态：报告生成失败 → 重试回调 generatePostmortem 而非 loadAnalysis', async () => {
    stubFetch({ fail: '/postmortem/' })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    expect(document.body.textContent).toContain('生成复盘报告失败')
    const retry = [...document.querySelectorAll('.m-btn')].find((b) =>
      b.textContent.includes('重试'),
    )
    const timelineBefore = fetchCalls.filter((u) => u.includes('/timeline/')).length
    const pmBefore = fetchCalls.filter((u) => u.includes('/postmortem/')).length
    retry.click()
    await vi.waitFor(() =>
      expect(fetchCalls.filter((u) => u.includes('/postmortem/')).length).toBe(pmBefore + 1),
    )
    expect(fetchCalls.filter((u) => u.includes('/timeline/')).length).toBe(timelineBefore)
  })

  it('报告生成中渲染骨架屏，成功后骨架屏消失、面板出现', async () => {
    const { promise: gate, resolve: release } = Promise.withResolvers()
    stubFetch({ postmortem: REPORT })
    const base = globalThis.fetch
    globalThis.fetch = vi.fn(async (url, opts) => {
      if (String(url).includes('/postmortem/')) await gate
      return base(url, opts)
    })
    const vm = await mountPage()
    vm.fingerprint = FP
    const pending = vm.generatePostmortem()
    await vm.$nextTick()

    const sk = document.querySelector('.m-skeleton')
    expect(sk).toBeTruthy()
    expect(sk.querySelectorAll('.m-skeleton-bar').length).toBe(4)

    release()
    await pending
    await vm.$nextTick()
    expect(document.querySelector('.m-skeleton')).toBeFalsy()
    expect(document.body.textContent).toContain('经验教训')
  })
})
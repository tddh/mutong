import { describe, it, expect, vi, beforeEach } from 'vitest'

/* 复盘页三态与「N 条已指派」计数：
   计数口径必须与表格 owner 非空行数一致（纯空白不算已指派）；
   加载=骨架屏、空=EmptyState、错误=提示+重试按钮回调取数函数。 */

const FP = 'fp-test-001'

// 最小报告数据：足以走通 renderPostmortemReport 的改进项表格/看板两个渲染点
const reportWith = (actionItems) => ({
  incident_title: '测试事故',
  severity: 'warning',
  action_items: actionItems,
})

const ITEMS = [
  { description: '加监控', owner: '张三', priority: 'high', category: 'detect' },
  { description: '改配置', owner: '  ', priority: 'low', category: 'prevent' },
  { description: '写文档', owner: '', priority: 'medium', category: 'other' },
  { description: '扩容', owner: '李四', priority: 'medium', category: 'mitigate' },
  { description: '无主项', priority: 'low', category: 'other' },
]

let fetchCalls

function stubFetch({ timeline = [], causal = null, postmortem = null, fail = null } = {}) {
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
        : String(url).includes('/postmortem/')
          ? postmortem
          : {}
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  })
}

// jsdom 无 canvas 实现，G6 建图会崩；本测试只关心 DOM 三态与计数，桩掉建图/销毁
vi.mock('../utils/topo-graph.js', () => ({
  renderTopoGraph: () => null,
  renderCausalGraph: () => null,
  destroyGraph: () => {},
}))

async function mountPage() {
  vi.resetModules()
  document.body.innerHTML = '<div id="app"></div>'
  // 页面模块在 import 时即 createApp().mount，每个用例需全新模块实例重新挂载，
  // 静态 import 只求值一次，无法配合 vi.resetModules 重挂载（同 alerts.smoke.test.ts）
  await import('../retrospective/retrospective.js')
  await vi.waitFor(() => expect(document.querySelector('.retrospective-page')).toBeTruthy(), {
    timeout: 3000,
  })
  return document.querySelector('#app').__vue_app__._instance.proxy
}

async function analyze(vm, fp = FP) {
  vm.fingerprint = fp
  await vm.loadAnalysis()
  await vm.$nextTick()
}

beforeEach(() => {
  sessionStorage.clear()
  stubFetch()
})

describe('改进项「N 条已指派」计数', () => {
  it('表格与看板标题徽标计数一致，且等于 owner 非空行数', async () => {
    stubFetch({ postmortem: reportWith(ITEMS) })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const badges = [...document.querySelectorAll('h3 span')].filter((el) =>
      el.textContent.includes('条已指派'),
    )
    // 表格 + 看板两个渲染点都带徽标
    expect(badges.length).toBe(2)
    for (const b of badges) expect(b.textContent).toBe('2 条已指派')

    // 与表格「负责人」列（第 3 列）非 '-' 行数严格一致（空白 owner 也渲染为 '-'）
    const ownerCells = [...document.querySelectorAll('tbody tr')].map(
      (tr) => tr.children[2].textContent,
    )
    expect(ownerCells.filter((t) => t !== '-').length).toBe(2)
  })

  it('全部未指派时两处均显示「0 条已指派」', async () => {
    stubFetch({ postmortem: reportWith([{ description: '无主项', owner: '' }]) })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const badges = [...document.querySelectorAll('h3 span')].filter((el) =>
      el.textContent.includes('条已指派'),
    )
    expect(badges.length).toBe(2)
    for (const b of badges) expect(b.textContent).toBe('0 条已指派')
  })

  it('action_items 为空时看板空态也带「0 条已指派」', async () => {
    stubFetch({ postmortem: reportWith([]) })
    const vm = await mountPage()
    vm.fingerprint = FP
    await vm.generatePostmortem()
    await vm.$nextTick()

    const badges = [...document.querySelectorAll('h3 span')].filter((el) =>
      el.textContent.includes('条已指派'),
    )
    expect(badges.length).toBe(1)
    expect(badges[0].textContent).toBe('0 条已指派')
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
    expect(sk.classList.contains('is-text')).toBe(true)
    expect(sk.querySelectorAll('.m-skeleton-bar').length).toBe(4)

    release()
    await pending
    await vm.$nextTick()
    expect(document.querySelector('.m-skeleton')).toBeFalsy()
  })

  it('空态：查询成功但无数据时渲染 EmptyState 并说明如何产生复盘', async () => {
    const vm = await mountPage()
    await analyze(vm)

    const empty = document.querySelector('.m-empty')
    expect(empty).toBeTruthy()
    expect(empty.textContent).toContain('暂无复盘数据')
    expect(empty.querySelector('.m-empty-desc').textContent).toContain('诊断')
    expect(document.querySelector('.m-skeleton')).toBeFalsy()
  })

  it('错误态：分析失败显示错误提示，「重试」重新调用取数接口', async () => {
    stubFetch({ fail: '/timeline/' })
    const vm = await mountPage()
    await analyze(vm)

    expect(document.body.textContent).toContain('加载分析数据失败')
    expect(document.querySelector('.m-empty')).toBeFalsy()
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

  it('错误态：报告生成失败时「重试」回调 generatePostmortem 而非 loadAnalysis', async () => {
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

  it('报告生成中渲染骨架屏，成功后骨架屏消失、报告出现', async () => {
    const { promise: gate, resolve: release } = Promise.withResolvers()
    stubFetch({ postmortem: reportWith(ITEMS) })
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
    expect(document.body.textContent).toContain('复盘报告')
  })
})
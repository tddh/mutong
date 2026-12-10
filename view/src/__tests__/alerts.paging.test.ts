import { describe, it, expect, vi, beforeEach } from 'vitest'

/* 告警页排序/分页（2026-12-10 P2 首批）：受控排序默认开始时间倒序、
   分页在排序后切片、行号跨页连续、筛选变化回第一页。整页真实挂载。 */

const N = 120
function mkAlerts() {
  return Array.from({ length: N }, (_, i) => ({
    fingerprint: 'fp-' + i,
    status: 'firing',
    labels: { alertname: 'A' + String(i).padStart(3, '0'), severity: i % 2 ? 'warning' : 'critical' },
    startsAt: new Date(Date.UTC(2026, 11, 10, 0, i)).toISOString(),
  }))
}

function stubFetch(alerts) {
  globalThis.fetch = vi.fn(async (url) => {
    const body = String(url).includes('/alerts') ? { alerts } : {}
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  })
}

async function mountPage() {
  vi.resetModules()
  document.body.innerHTML = '<div id="app"></div>'
  await import('../alerts/alerts.js')
  await vi.waitFor(() => expect(document.querySelector('.alerts-page')).toBeTruthy(), { timeout: 3000 })
  return document.querySelector('#app').__vue_app__._instance.proxy
}

beforeEach(() => {
  localStorage.clear()
  stubFetch(mkAlerts())
})

describe('告警表格分页', () => {
  it('默认每页 50 行、行号跨页连续，页码条总数正确', async () => {
    const vm = await mountPage()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(N))
    await vm.$nextTick()
    const bodyRows = document.querySelectorAll('.m-info-tbl tbody tr')
    expect(bodyRows.length).toBe(50)
    expect(document.querySelector('.m-pager').textContent).toContain(`共 ${N} 条`)
    // 第 2 页首行行号为 51
    vm.setPage(2)
    await vm.$nextTick()
    const firstCell = document.querySelector('.m-info-tbl tbody tr td')
    expect(firstCell.textContent.trim()).toBe('51')
  })

  it('默认排序开始时间倒序：首行是最新告警', async () => {
    const vm = await mountPage()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(N))
    await vm.$nextTick()
    expect(document.querySelector('.m-info-tbl tbody tr').textContent).toContain('A119')
  })

  it('点击告警名称表头切换升序并回第一页，aria-sort 同步', async () => {
    const vm = await mountPage()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(N))
    vm.setPage(3)
    await vm.$nextTick()
    const nameTh = [...document.querySelectorAll('.m-info-tbl thead th')].find((t) =>
      t.textContent.includes('告警名称'),
    )
    nameTh.click()
    await vm.$nextTick()
    expect(vm.page).toBe(1)
    expect(vm.sortKey).toBe('name')
    expect(vm.sortOrder).toBe('asc')
    expect(nameTh.getAttribute('aria-sort')).toBe('ascending')
    expect(document.querySelector('.m-info-tbl tbody tr').textContent).toContain('A000')
  })

  it('严重级别排序：critical 组聚合按最高档比较', async () => {
    const vm = await mountPage()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(N))
    vm.onSort({ key: 'severity', order: 'desc' })
    await vm.$nextTick()
    // 降序首行必为 critical（奇数下标 warning、偶数 critical）
    const first = vm.sortAlerts(vm.alerts)[0]
    expect(first.labels.severity).toBe('critical')
  })

  it('筛选变化重置回第一页', async () => {
    const vm = await mountPage()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(N))
    vm.setPage(3)
    vm.searchTerm = 'A0'
    vm.applyFilters()
    await vm.$nextTick()
    expect(vm.page).toBe(1)
  })
})
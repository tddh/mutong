import { describe, it, expect, vi, beforeEach } from 'vitest'

/* P2 二批（2026-12-10）：快捷键最小集（/ 聚焦搜索、Esc 关抽屉）与
   复盘编辑表单即时校验（红框 + 行内小字 + 保存拦截）。整页真实挂载。 */

function stubAlerts() {
  globalThis.fetch = vi.fn(async (url) => {
    const body = String(url).includes('/alerts')
      ? {
          alerts: [
            {
              fingerprint: 'fp-1',
              status: 'firing',
              labels: { alertname: 'KubePodCrashLooping', severity: 'critical' },
              startsAt: new Date().toISOString(),
            },
          ],
        }
      : {}
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
  })
}

async function mountAlerts() {
  vi.resetModules()
  document.body.innerHTML = '<div id="app"></div>'
  await import('../alerts/alerts.js')
  await vi.waitFor(() => expect(document.querySelector('.alerts-page')).toBeTruthy(), { timeout: 3000 })
  return document.querySelector('#app').__vue_app__._instance.proxy
}

beforeEach(() => {
  localStorage.clear()
  stubAlerts()
})

describe('告警页快捷键最小集', () => {
  it('按 / 聚焦搜索框；输入态内按 / 不劫持', async () => {
    await mountAlerts()
    const box = document.querySelector('.alerts-page input[type="search"]')
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true }))
    expect(document.activeElement).toBe(box)
    // 已聚焦输入框时再按 /：焦点不变且事件未被 preventDefault
    const ev = new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true })
    box.dispatchEvent(ev)
    expect(ev.defaultPrevented).toBe(false)
  })

  it('Esc 关闭详情抽屉；无抽屉时不动状态', async () => {
    const vm = await mountAlerts()
    await vi.waitFor(() => expect(vm.alerts.length).toBe(1))
    vm.selectAlert(vm.alerts[0])
    await vm.$nextTick()
    expect(vm.selectedAlert).toBeTruthy()
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await vm.$nextTick()
    expect(vm.selectedAlert).toBeNull()
  })
})

describe('复盘编辑表单即时校验', () => {
  const FP = 'fp-form'
  function stubRetro(report) {
    globalThis.fetch = vi.fn(async (url, opts) => {
      const u = String(url)
      let body = {}
      if (u.includes('/retrospective/history/')) body = { report_json: JSON.stringify(report) }
      else if (u.includes('/retrospective/postmortem/') && opts?.method === 'PUT') {
        body = { ...report, ...JSON.parse(opts.body) }
      }
      return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
    })
  }

  async function mountRetroEditing(report) {
    vi.resetModules()
    document.body.innerHTML = '<div id="app"></div>'
    await import('../retrospective-history/retrospective-history.js')
    await vi.waitFor(() => expect(document.querySelector('#app').children.length).toBeGreaterThan(0), {
      timeout: 3000,
    })
    const vm = document.querySelector('#app').__vue_app__._instance.proxy
    await vm.viewDetail(FP)
    vm.startEdit()
    await vm.$nextTick()
    return vm
  }

  const baseReport = {
    root_cause: '连接池耗尽',
    resolution: '扩大池并加告警',
    lessons_learned: ['压测覆盖连接池'],
    action_items: [{ description: '加池上限告警', priority: 'high', owner: 'tddh', due_date: '2026-12-20', status: 'open' }],
  }

  beforeEach(() => {
    vi.resetModules()
  })

  it('截止日期格式错：输入即红框+提示，保存被拦截；改对后可保存', async () => {
    stubRetro(baseReport)
    const vm = await mountRetroEditing(baseReport)
    vm.editForm.action_items[0].due_date = '2026-13-45'
    vm.validateForm()
    await vm.$nextTick()
    expect(vm.formErrors['action_items.0.due_date']).toBeTruthy()
    const bad = document.querySelector('input.is-invalid')
    expect(bad).toBeTruthy()
    expect(document.querySelector('.field-error').textContent).toContain('日期')
    await vm.saveEdit()
    expect(vm.editing).toBe(true) // 拦截：仍在编辑态
    expect(globalThis.fetch.mock.calls.some((c) => c[1]?.method === 'PUT')).toBe(false)
    vm.editForm.action_items[0].due_date = '2026-12-30'
    vm.validateForm()
    await vm.$nextTick()
    expect(vm.formErrors['action_items.0.due_date']).toBeUndefined()
    await vm.saveEdit()
    await vi.waitFor(() => expect(vm.editing).toBe(false))
  })

  it('诊断结论清空：红框提示且保存拦截；描述为空同样拦截', async () => {
    stubRetro(baseReport)
    const vm = await mountRetroEditing(baseReport)
    vm.editForm.root_cause = '   '
    vm.editForm.action_items[0].description = ''
    vm.validateForm()
    await vm.$nextTick()
    expect(vm.formErrors.root_cause).toBeTruthy()
    expect(vm.formErrors['action_items.0.description']).toBeTruthy()
    await vm.saveEdit()
    expect(vm.editing).toBe(true)
    expect(globalThis.fetch.mock.calls.some((c) => c[1]?.method === 'PUT')).toBe(false)
  })
})
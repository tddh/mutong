import { describe, it, expect, beforeEach, vi } from 'vitest'
import { nextTick } from 'vue'
import indexHtml from '../index.html?raw'

/* 仪表盘回归：useAsyncSection 曾返回 plain object of refs，setup 返回后模板不解包
   嵌套 ref，alertsSec.data.buckets 读到 Ref 本体 → TypeError 整页渲染中断（接口全 200 也白屏）。
   这里用真实 index.html 模板挂载，锁成功态渲染与单源失败隔离。 */
describe('dashboard page', () => {
  const loadPage = async (fetchImpl) => {
    vi.resetModules()
    document.body.innerHTML = indexHtml.slice(
      indexHtml.indexOf('<div id="app">'),
      indexHtml.indexOf('<script'),
    )
    globalThis.fetch = async (url) => fetchImpl(String(url))
    // 动态 import 是刻意的：main.js 顶层 mount，须 resetModules 后重新加载才能每用例重挂载
    await import('../main.js')
    await nextTick()
  }

  const json = (obj) =>
    new Response(JSON.stringify(obj), { headers: { 'Content-Type': 'application/json' } })

  const okRoutes = (url) => {
    if (url.includes('/stats/overview'))
      return json({ resources: { total: 3, nodes: 1, pods: 2 }, alerts: { active: 1, suppressed: 0 }, inspection: { issues: 2 } })
    if (url.includes('/stats/resource-total')) return json({ total: 3 })
    if (url.includes('/alerts'))
      return json({ alerts: [{ status: 'firing', severity: 'critical', startsAt: new Date().toISOString(), labels: { alertname: 'X', cluster: 'c1' } }] })
    if (url.includes('/inspection/trend')) return json({ trend: [{ date: '2026-12-08', count: 1 }, { date: '2026-12-09', count: 2 }] })
    if (url.includes('/inspection/reports')) return json({ reports: [] })
    if (url.includes('/executor/audit')) return json([])
    if (url.includes('/live/list')) return json({ items: [{ name: 'n1' }], totalCount: 1 })
    if (url.includes('/live/get'))
      return json({ resource_define: { status: { conditions: [{ type: 'Ready', status: 'True' }] } } })
    if (url.includes('/health')) return json({ status: 'healthy' })
    if (url.includes('/stats')) return json({ stats: { nodes: 1, pods: 2 } })
    if (url.includes('/clusters')) return json({ clusters: [{ name: 'c1', status: 'healthy' }] })
    return json({})
  }

  beforeEach(() => {
    localStorage.clear()
  })

  it('接口全成功时统计卡与图表渲染，不抛渲染错误', async () => {
    await loadPage(okRoutes)
    await vi.waitFor(() => {
      const cards = document.querySelectorAll('.m-stat-grid .m-stat-card')
      expect(cards.length).toBe(6)
    })
    expect(document.querySelector('.error-banner')).toBeNull()
    expect(document.body.textContent).not.toContain('加载失败')
  })

  it('告警源失败只让依赖它的区块出错误横幅，集群区不受拖累', async () => {
    await loadPage((url) =>
      url.includes('/alerts') ? Promise.reject(new Error('network offline')) : okRoutes(url),
    )
    await vi.waitFor(() => {
      const banners = [...document.querySelectorAll('.error-banner')]
      expect(banners.length).toBe(3)
      expect(banners.filter((b) => b.textContent.includes('告警数据加载失败')).length).toBe(2)
      expect(banners.some((b) => b.textContent.includes('事件数据加载失败'))).toBe(true)
    })
    expect(document.body.textContent).not.toContain('集群数据加载失败')
    expect(document.querySelectorAll('.m-stat-grid .m-stat-card').length).toBe(6)
  })
})
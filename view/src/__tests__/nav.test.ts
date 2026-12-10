import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import { mount } from '@vue/test-utils'
import { NavBar } from '../components/SharedComponents.js'
import { NAV_MORE, NAV_PRIMARY } from '../components/nav.config.js'

const here = dirname(fileURLToPath(import.meta.url))
const comp = readFileSync(resolve(here, '..', 'styles', 'components.css'), 'utf-8')

/* B 风格导航为左侧边栏：13 个入口分两组直显（主入口 + 可折叠的「更多」组），
   原「更多」下拉整套删除（hover 桥接、延迟收起、窄视口翻转测量都不再有存在理由）。
   这里钉的是新形态的交互与样式契约。 */
describe('侧边栏入口渲染', () => {
  it('主入口与次级入口分组直显，共 12 项且顺序与 nav.config 一致', () => {
    const w = mount(NavBar)
    const groups = w.findAll('.nav-links')
    expect(groups).toHaveLength(2)
    const hrefs = w.findAll('.nav-links a').map((n) => n.attributes('href'))
    expect(hrefs).toEqual([...NAV_PRIMARY, ...NAV_MORE].map((i) => i.href))
    w.unmount()
  })

  it('次级组带分组标题，主组不带', () => {
    const w = mount(NavBar)
    const groups = w.findAll('.nav-links')
    expect(groups[0].find('.nav-group-title').exists()).toBe(false)
    expect(groups[1].find('.nav-group-title').exists()).toBe(true)
    w.unmount()
  })

  it('当前路径对应入口标 active，其余不标', () => {
    const w = mount(NavBar)
    const active = w.findAll('.nav-links a.active')
    // jsdom 默认路径为 /，不匹配任何入口
    expect(active).toHaveLength(0)
    w.unmount()
  })

  it('下拉遗留物已彻底移除，不再渲染 nav-more/nav-pop', () => {
    const w = mount(NavBar)
    expect(w.find('.nav-more').exists()).toBe(false)
    expect(w.find('.nav-pop').exists()).toBe(false)
    expect(w.find('.nav-more-btn').exists()).toBe(false)
    expect(w.html()).not.toContain('aria-haspopup')
    w.unmount()
  })

  it('收起开关存在且可切换，状态持久化到 localStorage', async () => {
    localStorage.removeItem('mutong.nav.collapsed')
    const w = mount(NavBar)
    const btn = w.find('.nav-collapse')
    expect(btn.exists()).toBe(true)
    expect(w.find('.navbar').classes()).not.toContain('collapsed')
    await btn.trigger('click')
    expect(w.find('.navbar').classes()).toContain('collapsed')
    expect(localStorage.getItem('mutong.nav.collapsed')).toBe('1')
    // 收起态文字摘除、图标保留，入口 title 兜底可读
    expect(w.find('.nav-links a span').isVisible()).toBe(false)
    expect(w.find('.nav-links a').attributes('title')).toBeTruthy()
    await btn.trigger('click')
    expect(w.find('.navbar').classes()).not.toContain('collapsed')
    expect(localStorage.getItem('mutong.nav.collapsed')).toBe('0')
    w.unmount()
  })

  it('挂载时读取持久化的收起态', () => {
    localStorage.setItem('mutong.nav.collapsed', '1')
    const w = mount(NavBar)
    expect(w.find('.navbar').classes()).toContain('collapsed')
    w.unmount()
    localStorage.removeItem('mutong.nav.collapsed')
  })

  it('更多组可折叠：开关切换组内入口显隐，偏好持久化', async () => {
    localStorage.removeItem('mutong.nav.moreCollapsed')
    const w = mount(NavBar, { attachTo: document.body })
    const btn = w.find('.nav-group-toggle')
    expect(btn.exists()).toBe(true)
    expect(btn.attributes('aria-expanded')).toBe('true')
    const links = w.find('#nav-more-links')
    expect(links.isVisible()).toBe(true)
    await btn.trigger('click')
    expect(links.isVisible()).toBe(false)
    expect(btn.attributes('aria-expanded')).toBe('false')
    expect(localStorage.getItem('mutong.nav.moreCollapsed')).toBe('1')
    await btn.trigger('click')
    expect(links.isVisible()).toBe(true)
    expect(localStorage.getItem('mutong.nav.moreCollapsed')).toBe('0')
    w.unmount()
  })

  it('挂载时读取更多组折叠偏好；组内有当前页时强制展开', () => {
    localStorage.setItem('mutong.nav.moreCollapsed', '1')
    const w = mount(NavBar)
    expect(w.find('#nav-more-links').isVisible()).toBe(false)
    w.unmount()
    // jsdom 路径切到组内页面：折叠偏好仍在，但渲染强制展开保住 active 提示
    const prev = window.location.pathname
    window.history.replaceState(null, '', '/view/monitoring/index.html')
    const w2 = mount(NavBar)
    expect(w2.find('#nav-more-links').isVisible()).toBe(true)
    expect(localStorage.getItem('mutong.nav.moreCollapsed')).toBe('1')
    w2.unmount()
    window.history.replaceState(null, '', prev)
    localStorage.removeItem('mutong.nav.moreCollapsed')
  })
})

describe('侧边栏的样式契约', () => {
  const strip = comp.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\s+/g, ' ')
  const rule = (sel: string) => strip.match(new RegExp(`${sel.replace(/[.()]/g, '\\$&')}\\s*\\{[^}]*\\}`))?.[0] ?? ''

  it('侧栏宽度走 --nav-w 单源，全高 sticky 独立滚动', () => {
    const nav = rule(':where(.navbar)')
    expect(nav).toContain('width: var(--nav-w)')
    expect(nav).toContain('position: sticky')
    expect(nav).toContain('height: 100vh')
    expect(nav).toContain('overflow-y: auto')
    // 侧栏是 body 的横向 flex 子项，不得被压缩
    expect(nav).toContain('flex: none')
  })

  it('入口纵向排布，字号走 13px 档（侧栏比顶栏 pill 更紧凑）', () => {
    expect(rule(':where(.nav-links)')).toContain('flex-direction: column')
    expect(rule(':where(.nav-links a)')).toContain('--fs-300')
    expect(rule(':where(.nav-brand)')).toContain('--fs-500')
  })

  it('窄屏退回顶部横栏，高度交给 --nav-height 供页面 calc 扣除', () => {
    const media = strip.match(/@media \(max-width: 900px\)\s*\{[\s\S]*?\}\s*\}/)?.[0] ?? ''
    expect(media, '缺少窄屏导航媒体查询').toBeTruthy()
    expect(media).toContain('width: 100%')
    expect(media).toContain('height: var(--nav-height)')
    expect(media).toContain('flex-direction: row')
  })

  it('下拉桥接与翻转样式已随组件删除，不留死规则', () => {
    expect(strip).not.toContain('.nav-pop')
    expect(strip).not.toContain('.nav-more')
  })

  it('收起态走 --nav-w-rail 图标轨，窄屏顶栏不启用收起', () => {
    expect(rule(':where(.navbar.collapsed)')).toContain('width: var(--nav-w-rail)')
    const media = strip.match(/@media \(max-width: 900px\)\s*\{[\s\S]*?\}\s*\}/)?.[0] ?? ''
    expect(media).toContain(':where(.nav-collapse) { display: none; }')
  })

  it('更多组折叠开关与组容器有样式契约，rail/窄屏恒显组入口', () => {
    expect(rule(':where(.nav-group-toggle)')).toContain('cursor: pointer')
    expect(rule(':where(.nav-group-links)')).toContain('flex-direction: column')
    expect(rule(':where(.navbar.collapsed .nav-group-links)')).toContain('display: flex !important')
    const media = strip.match(/@media \(max-width: 900px\)\s*\{[\s\S]*?\}\s*\}/)?.[0] ?? ''
    expect(media).toContain(':where(.nav-group-links) { display: flex !important;')
  })
})
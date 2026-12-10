/* 主题读取层：canvas 与 G6 拿不到 CSS 变量，必须由 JS 侧把自定义属性读成色值。
   约定：只有这里允许出现色值读取，业务代码禁止再写字面色号（模式 C）。 */

const read = (name) => {
  try {
    // getComputedStyle 取自定义属性会带前导空格，必须 trim
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  } catch {
    return ''
  }
}

/** 读单个 token，取不到时回退 */
export function tok(name, fallback = '') {
  return read(name) || fallback
}

/** 一次性读出图表/拓扑所需的全部配色，供 force-graph 与 G6 建模使用 */
export function readTheme() {
  return {
    name: document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light',
    canvasBg: tok('--graph-canvas-bg', '#08090a'),
    nodeFill: tok('--graph-node-fill', '#161719'),
    nodeStroke: tok('--graph-node-stroke', '#23252a'),
    label: tok('--graph-label', '#8a8f98'),
    edge: tok('--graph-edge', '#3f4147'),
    tooltipBg: tok('--graph-tooltip-bg', 'rgba(255,255,255,0.08)'),
    tooltipFg: tok('--graph-tooltip-fg', '#f7f8f8'),
    text: tok('--text-primary', '#f7f8f8'),
    textMuted: tok('--text-muted', '#8a8f98'),
    surface: tok('--surface-card', '#0f1011'),
    border: tok('--border-default', '#23252a'),
    accent: tok('--accent', '#6e79d6'),
    /* 12 支分类色，索引从 1 开始，与 CSS 的 --chart-N 一一对应 */
    chart: Array.from({ length: 12 }, (_, i) => tok(`--chart-${i + 1}`, '#6e79d6')),
    sev: {
      critical: tok('--sev-critical-fg', '#eb5757'),
      error: tok('--sev-error-fg', '#e8927c'),
      warning: tok('--sev-warning-fg', '#f2c94c'),
      info: tok('--sev-info-fg', '#5b8def'),
      pass: tok('--sev-pass-fg', '#4cb782'),
      pending: tok('--sev-pending-fg', '#8a8f98'),
    },
  }
}

/**
 * 订阅主题变化。双保险：自定义事件（本页主动切换）+ MutationObserver
 * （跨标签页 storage 同步、或外部直接改属性）。返回退订函数。
 */
export function onThemeChange(fn) {
  const emit = () => fn(readTheme())
  window.addEventListener('mutong:theme', emit)
  let mo
  if (typeof MutationObserver !== 'undefined') {
    mo = new MutationObserver(emit)
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  }
  return () => {
    window.removeEventListener('mutong:theme', emit)
    if (mo) mo.disconnect()
  }
}

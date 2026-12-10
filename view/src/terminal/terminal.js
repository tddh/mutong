import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { createApp } from 'vue'
import { NavBar } from '../components/SharedComponents.js'
import { toast } from '../components/toast.js'
import { tok, onThemeChange } from '../styles/theme.js'
import '../styles/common.css'

// 独立挂载 NavBar 到 #vue-nav
const navApp = createApp({ components: { NavBar } })
navApp.mount('#vue-nav')

let term = null
let ws = null
let removeResizeListener = null
let removeThemeListener = null

/* 页面卸载路径：xterm 实例、WebSocket、window 监听都必须显式释放，
   否则 bfcache 往返或单页跳转后 resize 回调与 socket 继续存活。 */
function teardown() {
  if (removeResizeListener) {
    removeResizeListener()
    removeResizeListener = null
  }
  if (removeThemeListener) {
    removeThemeListener()
    removeThemeListener = null
  }
  if (ws) {
    ws.onopen = ws.onmessage = ws.onerror = ws.onclose = null
    ws.close()
    ws = null
  }
  if (term) {
    term.dispose()
    term = null
  }
  navApp.unmount()
}
window.addEventListener('pagehide', teardown)

/* xterm 拿不到 CSS 变量，配色一律经 theme.js 读 token。
   ANSI 16 色不做配置：--terminal-bg 在两套主题下都保持深色底，
   xterm 内置的亮色 ANSI 板在两种主题下对比度均足够；若映射 --st-*-fg，
   浅色主题会把 ANSI 压暗反而不可读。 */
function terminalTheme() {
  return {
    background: tok('--terminal-bg'),
    foreground: tok('--terminal-fg'),
    cursor: tok('--terminal-fg'),
    cursorAccent: tok('--terminal-bg'),
  }
}

async function init() {
  const namespaceSel = document.getElementById('namespaceSelect')
  const podSel = document.getElementById('podSelect')

  const resizeSender = (w, h) => {
    try {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'resize', width: w, height: h }))
      }
    } catch {
      // 发送 resize 消息失败时静默处理，不影响终端使用
    }
  }

  const urlParams = new URLSearchParams(location.search)
  const prefillNamespace = urlParams.get('namespace') || ''
  const prefillPod = urlParams.get('pod') || ''

  namespaceSel.innerHTML = ''
  let namespaces = ['default']
  try {
    const r = await fetch('/api/v1/terminal/namespaces')
    const d = await r.json()
    if (Array.isArray(d.namespaces) && d.namespaces.length > 0) {
      namespaces = d.namespaces
    }
  } catch {
    toast.error('获取命名空间列表失败')
  }

  namespaces.forEach((ns) => {
    const opt = document.createElement('option')
    opt.value = ns
    opt.text = ns
    namespaceSel.appendChild(opt)
  })

  namespaceSel.addEventListener('change', () => refreshPods())
  podSel.addEventListener('change', () => refreshContainers())

  if (prefillNamespace && namespaces.includes(prefillNamespace)) {
    namespaceSel.value = prefillNamespace
  } else {
    namespaceSel.value = 'default'
  }

  await refreshPods()

  if (prefillPod) {
    await new Promise((r) => setTimeout(r, 100))
    const podOptions = podSel.querySelectorAll('option')
    for (const opt of podOptions) {
      if (opt.value === prefillPod) {
        podSel.value = prefillPod
        await refreshContainers()
        break
      }
    }
  }

  term = new Terminal({
    cols: 80,
    rows: 24,
    cursorBlink: true,
    theme: terminalTheme(),
  })
  const host = document.getElementById('terminal')
  term.open(host)
  // 主题切换时终端配色跟随（teardown 里退订）
  removeThemeListener = onThemeChange(() => {
    if (term) term.options.theme = terminalTheme()
  })
  /* 以容器自身尺寸算行列：window.innerHeight 含导航与工具条，
     按它算出的行数会把终端撑出容器；且首屏必须算一次，
     原先只挂在 resize 事件上，首屏永远是写死的 24 行、页底空掉三分之二 */
  const fit = () => {
    if (!term) return
    const cols = Math.max(20, Math.floor(host.clientWidth / 9))
    const rows = Math.max(10, Math.floor(host.clientHeight / 18))
    term.resize(cols, rows)
    resizeSender(cols, rows)
    // 状态栏行列数随 fit 实时刷新（首屏与 window resize 共用此路径）
    updateDims(cols, rows)
  }
  requestAnimationFrame(fit)
  term.writeln('\x1b[32mWeb Terminal Ready\x1b[0m')
  term.writeln('Select namespace, pod, and container above to connect.')

  const connectBtn = document.getElementById('connectBtn')
  if (connectBtn) {
    connectBtn.addEventListener('click', () => connect())
  }

  term.onData((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(data)
    }
  })

  window.addEventListener('resize', fit)
  removeResizeListener = () => window.removeEventListener('resize', fit)

  // 状态栏 shell 段跟随下拉选择（切换后重连即用该 shell）
  const shellSel = document.getElementById('shellSelect')
  shellSel.addEventListener('change', updateShell)
  updateShell()
}

async function refreshPods() {
  const namespace = document.getElementById('namespaceSelect').value || 'default'
  const podSel = document.getElementById('podSelect')
  const containerSel = document.getElementById('containerSelect')

  podSel.innerHTML = '<option value="">-- Select Pod --</option>'
  containerSel.innerHTML = '<option value="">-- Select Container --</option>'

  try {
    const r = await fetch(`/api/v1/terminal/pods?namespace=${encodeURIComponent(namespace)}`)
    const d = await r.json()
    ;(d.pods || []).forEach((p) => {
      const opt = document.createElement('option')
      opt.value = p
      opt.text = p
      podSel.appendChild(opt)
    })
  } catch {
    toast.error('获取 Pod 列表失败')
  }
}

async function refreshContainers() {
  const namespace = document.getElementById('namespaceSelect').value || 'default'
  const pod = document.getElementById('podSelect').value
  const containerSel = document.getElementById('containerSelect')

  containerSel.innerHTML = '<option value="">-- Select Container --</option>'

  if (!pod) return

  try {
    const r = await fetch(
      `/api/v1/terminal/containers?namespace=${encodeURIComponent(namespace)}&pod=${encodeURIComponent(pod)}`,
    )
    const d = await r.json()
    ;(d.containers || []).forEach((c) => {
      const opt = document.createElement('option')
      opt.value = c
      opt.text = c
      containerSel.appendChild(opt)
    })
    ;(d.initContainers || []).forEach((c) => {
      const opt = document.createElement('option')
      opt.value = c
      opt.text = c + ' (init)'
      containerSel.appendChild(opt)
    })
    if (d.containers && d.containers.length > 0) {
      containerSel.value = d.containers[0]
    }
  } catch {
    toast.error('获取容器列表失败')
  }
}

function setStatus(state, text) {
  const status = document.getElementById('status')
  status.dataset.state = state
  status.textContent = text
}

/* 状态栏辅助段：行列数与当前 shell；连接态仍走 setStatus 的 dataset.state 着色 */
function updateDims(cols, rows) {
  document.getElementById('termDims').textContent = `${cols}×${rows}`
}

function updateShell() {
  const sel = document.getElementById('shellSelect')
  // 显示友好名（sh/bash），取选项文本而非路径
  document.getElementById('termShell').textContent = sel.selectedOptions[0]?.text || sel.value
}

function connect() {
  if (ws) {
    ws.close()
  }

  const namespace = document.getElementById('namespaceSelect').value || 'default'
  const pod = document.getElementById('podSelect').value
  const container = document.getElementById('containerSelect').value
  const shell = document.getElementById('shellSelect').value || '/bin/sh'

  if (!pod || !container) {
    term.writeln('\x1b[31mError: Please select pod and container first\x1b[0m')
    return
  }

  const cluster = 'default-cluster'
  const protocol = location.protocol === 'https:' ? 'wss' : 'ws'
  const url = `${protocol}://${location.host}/api/v1/terminal/ws?cluster=${encodeURIComponent(cluster)}&namespace=${encodeURIComponent(namespace)}&pod=${encodeURIComponent(pod)}&container=${encodeURIComponent(container)}&shell=${encodeURIComponent(shell)}`

  setStatus('connecting', 'connecting...')
  term.writeln(`\x1b[33mConnecting to ${namespace}/${pod}/${container}...\x1b[0m`)

  // 鉴权走同源 HttpOnly 会话 cookie，握手自动携带，无需在 URL 暴露 token
  ws = new WebSocket(url)
  ws.onopen = () => {
    setStatus('connected', 'connected')
    term.writeln('\x1b[32mConnected!\x1b[0m')
  }
  ws.onmessage = (ev) => {
    term.write(ev.data)
  }
  ws.onerror = () => {
    setStatus('error', 'error')
    term.writeln('\x1b[31mConnection error\x1b[0m')
  }
  ws.onclose = () => {
    setStatus('disconnected', 'disconnected')
    term.writeln('\x1b[33mDisconnected\x1b[0m')
  }
}

init()
import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, resolve, join } from 'node:path'

/* 模式 C 契约：业务代码禁写字面色号，取色只经语义 token（CSS var）或 styles/theme.js。
   此前这条约定只写在 theme.js 头注里，alerts.js 曾积累 62 处、topology 系 112 处字面色号，
   暗色换肤后这些旧亮色在深底上刺眼。这里把约定升级为可执行契约，防债务复发。 */

const here = dirname(fileURLToPath(import.meta.url))
const src = resolve(here, '..')
const view = resolve(src, '..')

/** 允许出现字面色号的位置：原始色板层、取色通道、K8s 品牌色、隐藏三页 */
const ALLOWED: Record<string, true> = {
  'styles/tokens.css': true, // 原始色板层，主题无关
  'styles/theme.light.css': true, // 语义层浅色定义
  'styles/theme.dark.css': true, // 语义层暗色定义
  'styles/theme.js': true, // 唯一取色通道，fallback 必须是色值
  'topology/k8s-icons.js': true, // K8s 官方品牌色 #326ce5，theme.test 钉死不随主题变
}
/** 隐藏页：无导航入口，monitoring 待重建为 Grafana 内嵌，本轮不迁移 */
const HIDDEN_DIRS = ['logs', 'monitoring', 'trace']

function walk(dir: string, base = ''): string[] {
  const out: string[] = []
  for (const name of readdirSync(dir)) {
    if (name === '__tests__' || name === 'node_modules') continue
    const rel = base ? `${base}/${name}` : name
    const abs = join(dir, name)
    if (statSync(abs).isDirectory()) {
      if (HIDDEN_DIRS.includes(rel)) continue
      out.push(...walk(abs, rel))
    } else if (/\.(js|ts|css|html)$/.test(name)) {
      out.push(rel)
    }
  }
  return out
}

const HEX = /#[0-9a-fA-F]{3,8}\b/g

describe('模式 C：业务代码不得写字面色号', () => {
  it('允许清单外的业务文件零字面色号', () => {
    const bad: string[] = []
    for (const rel of walk(src)) {
      if (ALLOWED[rel]) continue
      const text = readFileSync(join(src, rel), 'utf-8')
      let inComment = false
      for (const [i, line] of text.split('\n').entries()) {
        // 注释里的色号是说明文字（含 issue 引用 #5259、历史色号对照），不是样式取值
        const isHtml = rel.endsWith('.html')
        const open = isHtml ? '<!--' : '/*'
        const close = isHtml ? '-->' : '*/'
        let code = ''
        let rest = line
        while (rest.length) {
          if (inComment) {
            const end = rest.indexOf(close)
            if (end === -1) {
              rest = ''
            } else {
              inComment = false
              rest = rest.slice(end + close.length)
            }
          } else {
            const start = rest.indexOf(open)
            const lineComment = isHtml ? -1 : rest.indexOf('//')
            if (lineComment !== -1 && (start === -1 || lineComment < start)) {
              code += rest.slice(0, lineComment)
              rest = ''
            } else if (start === -1) {
              code += rest
              rest = ''
            } else {
              code += rest.slice(0, start)
              inComment = true
              rest = rest.slice(start + open.length)
            }
          }
        }
        const hits = code.match(HEX)
        if (hits) bad.push(`${rel}:${i + 1} ${hits.join(' ')}`)
      }
    }
    expect(bad, `发现字面色号，请改用语义 token：\n${bad.join('\n')}`).toEqual([])
  })

  it('K8s 品牌色仍是唯一被豁免的业务色值', () => {
    const text = readFileSync(join(src, 'topology/k8s-icons.js'), 'utf-8')
    const hits = [...new Set(text.match(HEX) ?? [])]
    expect(hits).toEqual(['#326ce5'])
  })
})

describe('默认暗色引导', () => {
  const viteConfig = readFileSync(resolve(view, 'vite.config.js'), 'utf-8')

  it('引导脚本在 head-prepend，早于样式执行', () => {
    expect(viteConfig).toContain("injectTo: 'head-prepend'")
  })

  it('无存储记录时默认暗色，只有显式存 light 才浅色', () => {
    const boot = viteConfig.match(/const THEME_BOOTSTRAP = `([^`]+)`/)?.[1] ?? ''
    expect(boot, '找不到引导脚本').toBeTruthy()
    // 默认分支必须是 dark：读不到 light 就设 dark
    expect(boot).toMatch(/===\s*'light'\s*\?\s*'light'\s*:\s*'dark'/)
    expect(boot).toContain("classList.add('theming')")
  })

  it('useTheme 的回退与引导一致，且两个主题都显式写属性', () => {
    const useTheme = readFileSync(join(src, 'composables/useTheme.js'), 'utf-8')
    // 回退值必须是 dark，否则引导设了 dark 而 ref 读成 light，首帧状态撕裂
    expect(useTheme).toMatch(/return\s+'dark'/)
    // light 不再靠"摘属性"表达，否则 MutationObserver 会把无属性读成默认暗色
    expect(useTheme).not.toContain('removeAttribute')
    expect(useTheme).toContain("el().setAttribute('data-theme', next)")
  })
})
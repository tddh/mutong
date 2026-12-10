import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync, existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'

/* 生产构建契约：vue 可能被 resolve 成 runtime-only，in-DOM/字符串模板页面
   mount 会静默 no-op 留下 {{ }} 原文（拓扑/复盘曾整页失效）。
   这里不依赖 vitest 的 alias（它指向全量构建，掩盖问题），直接检查 dist 产物：
   1) 编译器特征串必须存在于某个 chunk；
   2) 每个含模板的入口 chunk 必须（直接或经 NavBar）依赖编译器注册模块。 */
const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')
const dist = resolve(root, '..', 'dist')

// prod 构建会剔除 DEV-only 错误文案，改用 prod 仍保留的编译器内部标志
const COMPILER_MARKERS = ['inSFCRoot', 'onerr']

// dist 不入库：无构建产物时跳过（CI 先 build 再跑全量才会执行本契约）
describe.skipIf(!existsSync(dist))('生产产物必须自带模板编译器', () => {
  it('dist 某 chunk 含 compiler-core 特征串', () => {
    const files = readdirSync(resolve(dist, 'assets')).filter((f) => f.endsWith('.js'))
    const hit = files.filter((f) => {
      const s = readFileSync(resolve(dist, 'assets', f), 'utf-8')
      return COMPILER_MARKERS.every((m) => s.includes(m))
    })
    expect(hit.length, 'dist 中找不到模板编译器，in-DOM 模板页面将静默不挂载').toBeGreaterThan(0)
  })

  it('含模板的入口 chunk 依赖编译器注册模块所在 chunk', () => {
    const assets = resolve(dist, 'assets')
    const files = readdirSync(assets).filter((f) => f.endsWith('.js'))
    const src = Object.fromEntries(files.map((f) => [f, readFileSync(resolve(assets, f), 'utf-8')]))
    const depsOf = (f: string): string[] => [...src[f].matchAll(/from"\.\/([A-Za-z0-9_-]+\.js)"/g)].map((m) => m[1])
    // 编译器注册模块特征：import compiler-dom 的 compile 并调用 registerRuntimeCompiler
    const regChunk = files.find((f) => COMPILER_MARKERS.some((m) => src[f].includes(m)))
    expect(regChunk, '无编译器 chunk').toBeTruthy()
    const reaches = (f: string, seen = new Set<string>()): boolean => {
      if (f === regChunk) return true
      if (seen.has(f)) return false
      seen.add(f)
      return depsOf(f).some((d) => reaches(d, seen))
    }
    // 入口 = 不被其他 chunk 依赖的 chunk（页面入口）
    const imported = new Set(files.flatMap((f) => depsOf(f)))
    const entries = files.filter((f) => !imported.has(f))
    // 只检查源码里确有模板的入口：in-DOM(html 含 {{) 或字符串 template
    const tplEntries = entries.filter((f) => {
      const name = f.replace(/-[A-Za-z0-9_]+\.js$/, '')
      const htmlCandidates = [
        resolve(root, `${name}/index.html`),
        resolve(root, `${name}.html`),
        resolve(root, 'index.html'),
      ]
      const html = htmlCandidates.find((p) => {
        try {
          return readFileSync(p, 'utf-8').includes('{{')
        } catch {
          return false
        }
      })
      if (html) return true
      return /template:\s*[`'"]/.test(src[f])
    })
    const bad = tplEntries.filter((f) => !reaches(f))
    expect(bad, `入口未链到编译器: ${bad.join(',')}`).toEqual([])
  })
})
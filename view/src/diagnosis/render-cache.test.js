import { describe, it, expect } from 'vitest'
import { renderMarkdown, withRenderedHTML } from './diagnosis.js'

// 渲染缓存：assistant/tool 消息在内容变化时算一次 HTML；其它角色不解析。
describe('withRenderedHTML', () => {
  it('assistant 消息生成 html 且与 renderMarkdown 一致', () => {
    const msg = { role: 'assistant', content: '# 标题\n**根因**：quorum 不足' }
    withRenderedHTML(msg)
    expect(msg.html).toBe(renderMarkdown(msg.content))
    expect(msg.html).toContain('<h1')
  })

  it('内容更新后重算 html（流式/错误路径）', () => {
    const msg = { role: 'assistant', content: '第一段' }
    withRenderedHTML(msg)
    const first = msg.html
    msg.content += '\n\n⏱️ 响应中断，已返回部分结果。'
    withRenderedHTML(msg)
    expect(msg.html).not.toBe(first)
    expect(msg.html).toContain('响应中断')
  })

  it('user/system 消息不解析（模板走文本插值）', () => {
    const msg = { role: 'user', content: '**不是 markdown**' }
    withRenderedHTML(msg)
    expect(msg.html).toBeUndefined()
  })

  it('恶意 HTML 被消毒，不进 v-html', () => {
    const msg = { role: 'assistant', content: '<img src=x onerror=alert(1)>ok' }
    withRenderedHTML(msg)
    expect(msg.html).not.toContain('onerror')
  })

  it('空内容安全', () => {
    const msg = { role: 'assistant', content: '' }
    withRenderedHTML(msg)
    expect(msg.html).toBe('')
  })
})
// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import stack from './stack.json'
import { completeStackCheck } from './stack'
import PrivacyProofView from '@/views/PrivacyProofView.vue'

describe('scoped privacy evidence', () => {
  it('separates operator commitments and planned coverage from optional local protection', () => {
    const view = mount(PrivacyProofView, { global: { stubs: { RouterLink: true } } })
    expect(view.text()).toContain('站长承诺不人工查看')
    expect(view.text()).toContain('服务器仍会收到')
    expect(view.text()).toContain('此版本为所有用户默认开启 Chat、Responses 和 Messages 的服务端文本脱敏')
    expect(view.text()).toContain('本站线上启用状态未知')
    const download = view.get('a[href="https://github.com/yetone/Magpie/releases/latest"]')
    expect(download.text()).toContain('Magpie')
    expect(download.attributes('rel')).toBe('noopener noreferrer')
  })

  it('discloses simulated egress proof without claiming retention or deployment', () => {
    const view = mount(PrivacyProofView, {
      global: { stubs: { RouterLink: true } }
    })
    expect(view.get('h1').text()).toBe('隐私验单')
    expect(view.text()).toContain('模拟上游 · 已验证')
    expect(view.text()).toContain('隔离整栈 · 已抽查')
    expect(view.text()).toContain('生产整栈 · 未检查')
    expect(view.text()).toContain('RC7 历史验单')
    expect(view.text()).toContain('双轮工具调用')
    expect(view.text()).toContain(stack.executable_sha256)
    expect(view.text()).toContain('版本 · 未核验')
    expect(view.text()).toContain('测试时间（UTC）')
    expect(view.find('form').exists()).toBe(false)
  })
})

it('requires full storage and client evidence for the isolated stack result', () => {
  expect(completeStackCheck(stack)).toBe(true)
  for (const invalid of [{}, { ...stack, storage: ['pg_dump'] }, { ...stack, markers_absent: false },
    { ...stack, codex_goal: false }, { ...stack, claude_read: false }, { ...stack, policy_checked: false },
    { ...stack, rollback: { ...stack.rollback, policy_db_failure_forwarded: 1 } },
    { ...stack, claude_sse: false }, { ...stack, executable_sha256: '' }, { ...stack, environment: 'production' }]) {
    expect(completeStackCheck(invalid)).toBe(false)
  }
})

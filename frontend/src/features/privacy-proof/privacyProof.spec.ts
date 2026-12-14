// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import PrivacyProofView from '@/views/PrivacyProofView.vue'

describe('scoped privacy evidence', () => {
  it('discloses simulated egress proof without claiming retention or deployment', () => {
    const view = mount(PrivacyProofView, {
      global: { stubs: { RouterLink: true } }
    })
    expect(view.get('h1').text()).toBe('隐私验单')
    expect(view.text()).toContain('模拟上游 · 已验证')
    expect(view.text()).toContain('整栈 · 未检查')
    expect(view.text()).toContain('版本 · 未核验')
    expect(view.text()).toContain('测试时间（UTC）')
    expect(view.find('form').exists()).toBe(false)
  })
})

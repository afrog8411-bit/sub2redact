// @vitest-environment jsdom
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/en/common'
import dashboard from '@/i18n/locales/en/dashboard'
import PrivacyCenterView from '../PrivacyCenterView.vue'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<slot />' } }))

function render() {
  return mount(PrivacyCenterView, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, ...dashboard } } })],
      stubs: { RouterLink: RouterLinkStub }
    }
  })
}

describe('Privacy center', () => {
  it('shows the authenticated summary, protocol, date and privacy resources', async () => {
    const counts = { checked: 11, masked: 6, blocked: 2, items: 9, avg_ms: 1.5 }
    get.mockResolvedValueOnce({ data: {
      ...counts,
      daily: [{ ...counts, date: '2026-12-10' }],
      protocols: [{ ...counts, protocol: 'responses' }]
    } })
    const view = render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/privacy/summary')
    expect(view.findAll('dd').map(node => node.text())).toEqual(['11', '6', '2', '9', '1.5 ms'])
    expect(view.findAll('tbody th').map(node => node.text())).toEqual(['responses', '2026-12-10'])
    expect(view.getComponent(RouterLinkStub).props('to')).toBe('/privacy-proof')
    expect(view.get('a[target="_blank"]').attributes('href')).toBe('https://github.com/yetone/Magpie/releases/latest')
  })

  it('distinguishes errors from a successful refresh with no checks', async () => {
    get.mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ data: { checked: 0, daily: [], protocols: [] } })
    const view = render()
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('Could not load')
    expect(view.find('dl').exists()).toBe(false)
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.get('[role="status"]').text()).toContain('No checks recorded')
    expect(view.find('[role="alert"]').exists()).toBe(false)
  })
})

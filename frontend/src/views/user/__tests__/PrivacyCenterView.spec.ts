// @vitest-environment jsdom
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/en/common'
import dashboard from '@/i18n/locales/en/dashboard'
import PrivacyCenterView from '../PrivacyCenterView.vue'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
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
  const summary = vi.fn()
  const policies = vi.fn()
  const key = { id: 17, name: 'Personal', mode: 'standard', version: 3 }
  beforeEach(() => {
    put.mockReset().mockResolvedValue({})
    summary.mockReset().mockResolvedValue({ data: { checked: 0, daily: [], protocols: [] } })
    policies.mockReset().mockResolvedValue({ data: { keys: [], enhanced_available: true } })
    get.mockReset().mockImplementation((url: string) => url === '/privacy/policies' ? policies() : summary())
  })

  it('shows the authenticated summary, protocol, date and privacy resources', async () => {
    const counts = { checked: 11, masked: 6, blocked: 2, items: 9, avg_ms: 1.5 }
    summary.mockResolvedValueOnce({ data: {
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
    summary.mockRejectedValueOnce(new Error())
    const view = render()
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('Could not load')
    expect(view.find('dl').exists()).toBe(false)
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.get('[role="status"]').text()).toContain('No checks recorded')
    expect(view.find('[role="alert"]').exists()).toBe(false)
  })

  it('offers only protected modes and saves the selected key with its latest version', async () => {
    const other = { ...key, id: 8 }
    policies.mockResolvedValueOnce({ data: { keys: [other, key], enhanced_available: true } })
      .mockResolvedValue({ data: { keys: [other, { ...key, mode: 'enhanced', version: 4 }], enhanced_available: true } })
    const view = render()
    await flushPromises()
    expect(view.text()).toContain('Basic protection stays on')
    expect(view.text()).toContain('8 KiB')
    expect(view.text()).toContain('64 distinct scanned fields')
    const group = view.get('[aria-labelledby="policy-17"]')
    expect(group.findAll('button').map(button => button.text())).toEqual(['Standard', 'Enhanced'])
    await group.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/privacy/policies/17', { mode: 'enhanced', version: 3 })
    expect(group.get('[aria-pressed="true"]').text()).toBe('Enhanced')
    await group.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith('/privacy/policies/17', { mode: 'standard', version: 4 })
  })

  it.each([[409, 'changed elsewhere'], [503, 'Could not confirm']] as const)(
    'reloads settings after a %i without silently retrying', async (status, message) => {
      policies.mockResolvedValue({ data: { keys: [key], enhanced_available: true } })
      put.mockRejectedValueOnce({ status })
      const view = render()
      await flushPromises()
      await view.get('[aria-pressed="false"]').trigger('click')
      await flushPromises()
      expect(view.get('[role="alert"]').text()).toContain(message)
      expect(policies).toHaveBeenCalledTimes(2)
      expect(put).toHaveBeenCalledTimes(1)
      expect(view.get('[aria-pressed="true"]').text()).toBe('Standard')
    }
  )

  it('recovers from unavailable policies and disables unavailable enhanced mode', async () => {
    policies.mockRejectedValueOnce(new Error()).mockResolvedValue({ data: { keys: [key], enhanced_available: false } })
    const view = render()
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('Could not load key settings')
    await view.get('[aria-labelledby="policy-title"] button').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('Enhanced mode is currently unavailable')
    expect(view.get('[aria-pressed="false"]').attributes('disabled')).toBeDefined()
    expect(put).not.toHaveBeenCalled()
  })
})

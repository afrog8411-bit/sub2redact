// @vitest-environment jsdom
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import { routeLocationKey, type LocationQuery } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/en/common'
import dashboard from '@/i18n/locales/en/dashboard'
import PrivacyCenterView from '../PrivacyCenterView.vue'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
let auth: { isAuthenticated: boolean; user: { id: number } | null }
let route: { query: LocationQuery }
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<slot />' } }))

function render() {
  return mount(PrivacyCenterView, {
    global: {
      provide: { [routeLocationKey as symbol]: route },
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
    auth = reactive({ isAuthenticated: true, user: { id: 1 } })
    route = reactive({ query: {} as LocationQuery })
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
      protocols: ['responses', 'images', 'gemini'].map(protocol => ({ ...counts, protocol }))
    } })
    const view = render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/privacy/summary', { signal: expect.any(AbortSignal) })
    expect(view.findAll('dd').map(node => node.text())).toEqual(['11', '6', '2', '9', '1.5 ms'])
    expect(view.findAll('tbody th').map(node => node.text())).toEqual(['responses', 'images', 'gemini', '2026-12-10'])
    const notice = view.get('[role="note"]')
    expect(notice.text()).toContain('only message text and image prompts')
    expect(notice.text()).toContain('still redact the message text when you attach images or files')
    expect(notice.text()).toContain('Image OCR is optional per API key and off by default')
    expect(notice.text()).toContain('Requests with remote or unreadable images are rejected')
    expect(notice.text()).toContain('Text file contents, filenames and metadata')
    expect(notice.text()).toContain('not 100% reliable')
    expect(notice.text()).toContain('prompt cache hits')
    expect(notice.get('a').attributes('href')).toBe('/privacy-proof')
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
    expect(view.find('[role=switch]').exists()).toBe(false)
    expect(view.text()).toContain('server-side rules')
    expect(view.text()).toContain('8 KiB')
    expect(view.text()).toContain('64 distinct scanned fields')
    const group = view.get('[aria-labelledby="policy-17"]')
    expect(group.findAll('button').map(button => button.text())).toEqual(['Standard', 'Enhanced'])
    await group.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/privacy/policies/17', { mode: 'enhanced', version: 3 }, { signal: expect.any(AbortSignal) })
    expect(group.get('[aria-pressed="true"]').text()).toBe('Enhanced')
    await group.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith('/privacy/policies/17', { mode: 'standard', version: 4 }, { signal: expect.any(AbortSignal) })
  })

  it('toggles OCR independently and allows disabling it during an outage', async () => {
    const other = { ...key, id: 8, image_ocr: false }
    const snapshot = (on: boolean, version: number, available: boolean) => ({ data: {
      keys: [{ ...key, mode: 'enhanced', version, image_ocr: on }, other],
      enhanced_available: true, image_ocr_available: available
    } })
    policies.mockResolvedValueOnce(snapshot(false, 3, true))
      .mockResolvedValueOnce(snapshot(true, 4, false))
      .mockResolvedValueOnce(snapshot(false, 5, false))
    const view = render()
    await flushPromises()
    expect(view.findAll('[role=switch]').map(el => el.attributes('aria-checked'))).toEqual(['false', 'false'])
    await view.get('[role=switch]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/privacy/policies/17', { mode: 'enhanced', version: 3, image_ocr: true }, { signal: expect.any(AbortSignal) })
    expect(view.findAll('[role=switch]')).toHaveLength(1)
    expect(view.get('[role=switch]').attributes('aria-checked')).toBe('true')
    await view.get('[role=switch]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenLastCalledWith('/privacy/policies/17', { mode: 'enhanced', version: 4, image_ocr: false }, { signal: expect.any(AbortSignal) })
    expect(view.find('[role=switch]').exists()).toBe(false)
    view.unmount()
  })

  it('isolates the linked key even with duplicate names and updates the target without extra requests', async () => {
    route.query.key_id = '17'
    const other = { ...key, id: 8, version: 0 }
    policies.mockResolvedValueOnce({ data: { keys: [other, key], enhanced_available: true } })
      .mockResolvedValue({ data: { keys: [other, { ...key, mode: 'enhanced', version: 4 }], enhanced_available: true } })
    const view = render()
    await flushPromises()
    const section = view.get('[aria-labelledby="policy-title"]')
    expect(section.classes()).toContain('order-first')
    expect(section.getComponent(RouterLinkStub).props('to')).toBe('/privacy')
    expect(section.findAll('[role="group"]')).toHaveLength(1)
    expect(section.get('li').text()).toContain('#17')
    await section.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/privacy/policies/17', { mode: 'enhanced', version: 3 }, { signal: expect.any(AbortSignal) })
    expect(section.get('[aria-pressed="true"]').text()).toBe('Enhanced')
    route.query.key_id = '8'
    await nextTick()
    expect(section.get('li').text()).toContain('#8')
    expect(section.get('[aria-pressed="true"]').text()).toBe('Standard')
    route.query = {}
    await nextTick()
    expect(section.findAll('[role="group"]')).toHaveLength(2)
    expect(policies).toHaveBeenCalledTimes(2)
    expect(put).toHaveBeenCalledTimes(1)
    view.unmount()
  })

  it('does not fall back to another key or echo user input for an invalid or missing target', async () => {
    policies.mockResolvedValue({ data: { keys: [key], enhanced_available: true } })
    const view = render()
    await flushPromises()
    for (const value of ['999', '017', '17.0', '', null, '17abc', 'sk-undisclosed', ['17', '17']]) {
      route.query.key_id = value
      await nextTick()
      expect(view.get('[role="alert"]').text()).toContain('could not be found')
      expect(view.find('[role="group"]').exists()).toBe(false)
      expect(view.text()).not.toContain('sk-undisclosed')
    }
    expect(put).not.toHaveBeenCalled()
    expect(policies).toHaveBeenCalledOnce()
    view.unmount()
  })

  it('clears the old setting when both a save and its verification fail', async () => {
    route.query.key_id = '17'
    policies.mockResolvedValueOnce({ data: { keys: [key], enhanced_available: true } }).mockRejectedValueOnce(new Error())
    put.mockRejectedValueOnce({ status: 503 })
    const view = render()
    await flushPromises()
    await view.get('[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('Could not confirm')
    expect(view.text()).toContain('Could not load key settings')
    expect(view.find('[role="group"]').exists()).toBe(false)
    expect(view.text()).not.toContain('could not be found')
    expect(put).toHaveBeenCalledOnce()
    view.unmount()
  })

  it('discards pending saves and summary results after logout without reloading another account', async () => {
    let finishSave!: (error: unknown) => void
    let finishSummary!: (value: unknown) => void
    summary.mockReturnValueOnce(new Promise(done => { finishSummary = done }))
    put.mockReturnValueOnce(new Promise((_, reject) => { finishSave = reject }))
    policies.mockResolvedValueOnce({ data: { keys: [key], enhanced_available: true } })
    const view = render()
    await flushPromises()
    await view.get('[aria-pressed="false"]').trigger('click')
    auth.isAuthenticated = false
    auth.user = null
    await nextTick()
    expect(view.text()).not.toContain(key.name)
    expect(put.mock.calls[0][2].signal.aborted).toBe(true)
    auth.user = { id: 2 }
    auth.isAuthenticated = true
    await flushPromises()
    finishSave({ status: 409 })
    finishSummary({ data: { checked: 10, items: 1, masked: 1, blocked: 0, avg_ms: 1, daily: [], protocols: [] } })
    await flushPromises()
    expect(view.text()).toContain('No checks recorded')
    expect(view.text()).toContain('No API keys yet')
    expect(view.find('[role="alert"]').exists()).toBe(false)
    expect(policies).toHaveBeenCalledTimes(2)
    view.unmount()
  })

  it('removes the editor when another tab switches accounts', async () => {
    route.query.key_id = '17'
    policies.mockResolvedValueOnce({ data: { keys: [key], enhanced_available: true } })
    const view = render()
    await flushPromises()
    const button = view.get('[aria-pressed="false"]')
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_user', newValue: '{"id":2}' }))
    await button.trigger('click')
    expect(view.text()).not.toContain(key.name)
    expect(view.get('[role="alert"]').text()).toContain('Refresh the page')
    expect(put).not.toHaveBeenCalled()
    view.unmount()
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

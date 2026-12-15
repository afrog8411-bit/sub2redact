import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import VersionBadge from '../VersionBadge.vue'

const app = vi.hoisted(() => ({
  buildType: 'sub2redact',
  currentVersion: '1.0.0',
  latestVersion: '1.1.0',
  hasUpdate: true,
  releaseInfo: { html_url: 'https://example.org/releases/latest' },
  fetchVersion: vi.fn()
}))

vi.mock('@/stores', () => ({ useAppStore: () => app, useAuthStore: () => ({ isAdmin: true }) }))
vi.mock('@/api/admin/system', () => ({}))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({}) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

async function openBadge(buildType: string, hasUpdate: boolean) {
  app.fetchVersion.mockClear()
  app.buildType = buildType
  app.hasUpdate = hasUpdate
  app.latestVersion = hasUpdate ? '1.1.0' : app.currentVersion
  const wrapper = mount(VersionBadge, { global: { stubs: { Icon: true } } })
  await wrapper.get('button').trigger('click')
  return wrapper
}

describe('VersionBadge', () => {
  it.each([true, false])('keeps upstream checks read-only for sub2redact (hasUpdate=%s)', async (hasUpdate) => {
    const wrapper = await openBadge('sub2redact', hasUpdate)
    expect(app.fetchVersion).toHaveBeenCalledWith(false)
    expect(wrapper.text()).toContain(`version.upstreamVersion: v${app.latestVersion}`)
    expect(wrapper.text()).toContain('version.sub2redactHint')
    expect(wrapper.find('a').exists()).toBe(false)
    expect(wrapper.findAll('button').map(button => button.attributes('title'))).toEqual([
      'version.upstreamVersion',
      'version.refresh'
    ])
    await wrapper.get('[title="version.refresh"]').trigger('click')
    expect(app.fetchVersion).toHaveBeenLastCalledWith(true)
  })

  it.each([
    ['source', true, 'version.sourceModeHint'],
    ['release', true, 'version.updateNow'],
    ['release', false, 'version.rollback']
  ] as const)('preserves %s controls (hasUpdate=%s)', async (buildType, hasUpdate, label) => {
    const wrapper = await openBadge(buildType, hasUpdate)
    expect(wrapper.text()).toContain(label)
  })
})

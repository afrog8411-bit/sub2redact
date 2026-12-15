// @vitest-environment jsdom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import evidence from './evidence.json'
import stack from './stack.json'
import { completeMagpieCheck, completeStackCheck } from './stack'
import PrivacyProofView from '@/views/PrivacyProofView.vue'

const request = vi.fn()
const report = {
  commit: 'a'.repeat(40),
  binary_sha256: 'b'.repeat(64),
  receipt_match: true,
  tested_utc: '2026-12-15T04:05:06Z'
}
const options = { global: { stubs: { RouterLink: true } } } as const
const buildSection = 'section[aria-labelledby="build-heading"]'
const matched = '服务端自报 · 隔离验单摘要匹配'

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.stubGlobal('fetch', request.mockReset().mockRejectedValue(new Error('offline')))
})
afterEach(() => vi.unstubAllGlobals())

async function render() {
  const view = mount(PrivacyProofView, options)
  await flushPromises()
  return view
}

function respond(data: unknown, code = 0, ok = true) {
  request.mockResolvedValueOnce({ ok, json: async () => ({ code, data }) })
}

describe('scoped privacy evidence', () => {
  it('separates operator commitments and planned coverage from optional local protection', async () => {
    const view = await render()
    expect(view.text()).toContain('站长承诺不人工查看')
    expect(view.text()).toContain('服务器仍会收到')
    expect(view.text()).toContain('此版本为所有用户默认开启 Chat、Responses、Messages、Images 和 Gemini 的服务端文本脱敏')
    expect(view.text()).toContain('默认脱敏范围为消息正文和图片提示词')
    expect(view.text()).toContain('正文仍会脱敏')
    expect(view.text()).toContain('关闭时图片不脱敏')
    expect(view.text()).toContain('遮挡识别出的敏感文字，可能漏检')
    expect(view.text()).toContain('人脸和文件附件不受保护')
    expect(view.text()).toContain('文本文件内容、文件名和元数据可能原样发给模型供应商')
    expect(view.get('[lang="en"]').text()).toContain('Text file contents, filenames and metadata')
    expect(view.text()).toContain('未识别的内容可能发往模型供应商')
    expect(view.text()).toContain('缓存命中率、Token 用量和费用都可能变化')
    expect(view.text()).toContain('本站线上启用状态未知')
    const download = view.get('a[href="https://github.com/yetone/Magpie/releases/latest"]')
    expect(download.text()).toContain('Magpie')
    expect(download.attributes('rel')).toBe('noopener noreferrer')
  })

  it('keeps synthetic egress and retention samples when the public request fails', async () => {
    const view = await render()
    expect(view.get('h1').text()).toBe('隐私验单')
    expect(view.text()).toContain('模拟上游 · 已验证')
    expect(view.text()).toContain('隔离整栈 · 已抽查')
    expect(view.text()).toContain('生产整栈 · 未检查')
    expect(view.text()).toContain('RC9 历史验单')
    expect(view.text()).toContain('Nginx')
    expect(view.text()).toContain('502')
    expect(view.text()).toContain('备份恢复')
    expect(view.text()).toContain('双轮工具调用')
    expect(view.text()).toContain(stack.executable_sha256)
    expect(view.text()).toContain('版本 · 未核验')
    expect(view.get(buildSection).text()).not.toContain(stack.executable_sha256)
    expect(view.get(buildSection).find('a').exists()).toBe(false)
    expect(view.text()).toContain('测试时间（UTC）')
    expect(view.find('form').exists()).toBe(false)
  })

  it('reports only the startup check with a fixed source link and a separate historical digest', async () => {
    respond({ ...report, url: 'https://untrusted.invalid/', message: '线上脱敏已核验' })
    const view = await render()
    expect(request).toHaveBeenCalledTimes(1)
    expect(request).toHaveBeenCalledWith('/api/v1/privacy/build', {
      credentials: 'omit', cache: 'no-store', redirect: 'error', referrerPolicy: 'no-referrer', signal: expect.any(AbortSignal)
    })
    const build = view.get(buildSection)
    expect(build.text()).toContain(matched)
    expect(build.text()).toContain('启动时')
    expect(build.text()).toContain('本站线上启用状态未知')
    expect(build.text()).toContain('无法确认生产配置')
    expect(build.text()).toContain('无法证明你的请求实际经过了脱敏')
    expect(build.text()).toContain(report.binary_sha256)
    expect(build.get('time').attributes('datetime')).toBe(report.tested_utc)
    const source = build.get('a')
    expect(source.text()).toContain(report.commit)
    expect(source.attributes('href')).toBe('https://github.com/afrog8411-bit/sub2redact/commit/' + report.commit)
    expect(source.attributes('rel')).toBe('noopener noreferrer')
    expect(view.html()).not.toContain('untrusted.invalid')
    expect(view.text()).not.toContain('线上脱敏已核验')
    expect(view.text()).toContain('无法独立核验运营者')
    expect(view.text()).toContain('生产整栈 · 未检查')
    expect(view.text()).toContain('RC9 历史验单')
    expect(view.text()).toContain(stack.executable_sha256)
    expect(build.text()).not.toContain(stack.executable_sha256)
  })

  it('does not infer a match from the bundled RC9 digest or timestamp', async () => {
    respond({ ...report, receipt_match: false, binary_sha256: stack.executable_sha256, tested_utc: stack.tested_utc })
    const build = (await render()).get(buildSection)
    expect(build.text()).toContain('版本 · 未核验')
    expect(build.text()).toContain(stack.executable_sha256)
    expect(build.text()).not.toContain(matched)
    expect(build.find('time').exists()).toBe(false)
  })

  it('does not invent a source version for a matching binary with no commit', async () => {
    respond({ ...report, commit: '' })
    const build = (await render()).get(buildSection)
    expect(build.text()).toContain('版本 · 未核验')
    expect(build.text()).toContain(matched)
    expect(build.find('a').exists()).toBe(false)
  })

  it('keeps the samples usable during a stalled check and cancels the request', async () => {
    vi.useFakeTimers()
    try {
      request.mockImplementationOnce((_, { signal }) => new Promise((_, reject) => {
        signal.addEventListener('abort', () => reject(new Error('aborted')))
      }))
      const view = mount(PrivacyProofView, options)
      const signal = request.mock.calls[0][1].signal
      expect(signal.aborted).toBe(false)
      expect(view.text()).toContain('版本 · 未核验')
      expect(view.text()).toContain('RC9 历史验单')
      await vi.advanceTimersByTimeAsync(5000)
      expect(signal.aborted).toBe(true)
      expect(view.text()).toContain('本站线上启用状态未知')
      expect(view.text()).not.toContain(matched)
    } finally {
      vi.useRealTimers()
    }
  })

  it.each([
    ['HTTP error', () => respond(report, 0, false)],
    ['application error', () => respond(report, 1)],
    ['malformed JSON', () => request.mockResolvedValueOnce({ ok: true, json: () => Promise.reject(new SyntaxError()) })],
    ['empty response', () => respond(null)],
    ['missing fields', () => respond({})],
    ['empty fields', () => respond({ commit: '', binary_sha256: '', receipt_match: false, tested_utc: '' })],
    ['empty digest', () => respond({ ...report, binary_sha256: '' })],
    ['missing digest', () => respond({ ...report, binary_sha256: undefined })],
    ['empty time', () => respond({ ...report, tested_utc: '' })],
    ['missing time', () => respond({ ...report, tested_utc: undefined })]
  ] as const)('keeps deployment unknown and historical samples visible on %s', async (_, setup) => {
    setup()
    const view = await render()
    const build = view.get(buildSection)
    expect(build.text()).toContain('版本 · 未核验')
    expect(build.text()).toContain('本站线上启用状态未知')
    expect(build.text()).not.toContain(matched)
    expect(build.find('time').exists()).toBe(false)
    expect(view.text()).toContain('RC9 历史验单')
    expect(view.text()).toContain('独立 Magpie 入口 · 历史模拟验单')
  })

  it.each([
    { commit: report.commit + '/../../untrusted.invalid' },
    { commit: 'javascript:alert(1)' },
    { commit: [report.commit] },
    { commit: 'A'.repeat(40) },
    { binary_sha256: '<img src=x onerror="alert(1)">' },
    { binary_sha256: 'B'.repeat(64) },
    { binary_sha256: [report.binary_sha256] },
    { receipt_match: 'true' },
    { receipt_match: 1 },
    { tested_utc: '2026-02-31T00:00:00Z' },
    { tested_utc: '2026-12-15T04:05:06' },
    { tested_utc: '2026-12-15' },
    { tested_utc: report.tested_utc + '<script>alert(1)</script>' }
  ])('rejects malformed public data %j', async invalid => {
    respond({ ...report, ...invalid })
    const build = (await render()).get(buildSection)
    expect(build.text()).toContain('版本 · 未核验')
    expect(build.text()).not.toContain(matched)
    expect(build.html()).not.toContain('alert(1)')
    expect(build.find('a, dl, time').exists()).toBe(false)
  })

  it('never substitutes the server report for missing historical evidence', async () => {
    vi.resetModules()
    vi.doMock('./stack.json', () => ({ default: {} }))
    vi.doMock('./evidence.json', () => ({ default: {} }))
    try {
      respond(report)
      const { default: View } = await import('@/views/PrivacyProofView.vue')
      const view = mount(View, options)
      await flushPromises()
      expect(view.text()).toContain(matched)
      expect(view.text()).toContain('模拟上游 · 无已发布验单')
      expect(view.text()).toContain('隔离整栈 · 未检查')
      expect(view.text()).not.toContain('RC9 历史验单')
      expect(view.text()).not.toContain('历史模拟验单')
      expect(view.text()).not.toContain('已验证')
      expect(view.text()).not.toContain('已抽查')
    } finally {
      vi.doUnmock('./stack.json')
      vi.doUnmock('./evidence.json')
      vi.resetModules()
    }
  })
})

it('requires full storage and client evidence for the isolated stack result', () => {
  expect(completeStackCheck(stack)).toBe(true)
  for (const invalid of [null, {}, { ...stack, storage: ['pg_dump'] }, { ...stack, markers_absent: false },
    { ...stack, codex_goal: false }, { ...stack, claude_read: false }, { ...stack, policy_checked: false },
    { ...stack, claude_edit: false }, { ...stack, update_guard: false }, { ...stack, backup: undefined },
    { ...stack, backup: { ...stack.backup, usage_digest_matched: false } },
    { ...stack, proxy: undefined }, { ...stack, proxy: { ...stack.proxy, markers_absent: false } },
    { ...stack, proxy: { ...stack.proxy, error_log_checked: false } },
    { ...stack, proxy: { ...stack.proxy, statuses: [200] } },
    { ...stack, rollback: { ...stack.rollback, policy_db_failure_forwarded: 1 } },
    { ...stack, claude_sse: false }, { ...stack, executable_sha256: '' }, { ...stack, environment: 'production' }]) {
    expect(completeStackCheck(invalid)).toBe(false)
  }
})

it('requires the independent Magpie run, observation point and all six cases', () => {
  expect(completeMagpieCheck(evidence)).toBe(true)
  for (const invalid of [null, {}, { ...evidence, egress: undefined }, { ...evidence, software: undefined },
    { ...evidence, environment: 'production' }, { ...evidence, run_at_utc: '' },
    { ...evidence, egress: { ...evidence.egress, status: 'not_run' } },
    { ...evidence, egress: { ...evidence.egress, observation_point: 'other' } },
    { ...evidence, egress: { ...evidence.egress, cases: evidence.egress.cases.slice(1) } }]) {
    expect(completeMagpieCheck(invalid)).toBe(false)
  }
})

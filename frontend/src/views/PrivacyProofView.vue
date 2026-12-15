<template>
  <main class="min-h-screen bg-slate-950 px-5 pb-16 pt-6 text-slate-100 sm:px-8 sm:pt-10">
    <div class="mx-auto max-w-5xl">
      <nav class="flex items-center justify-between border-b border-slate-800 pb-5">
        <router-link to="/home" class="group inline-flex min-h-10 items-center gap-2 text-sm text-slate-300 hover:text-white">
          <Icon name="arrowLeft" size="sm" class="motion-safe:transition-transform motion-safe:group-hover:-translate-x-1" aria-hidden="true" />
          返回首页
        </router-link>
        <span class="inline-flex items-center gap-2 font-semibold tracking-tight text-slate-200">
          <Icon name="shield" class="text-teal-300" aria-hidden="true" /> Sub2Redact
        </span>
      </nav>
      <h1 class="mt-8 text-3xl font-semibold tracking-tight sm:mt-12 sm:text-5xl">隐私验单</h1>
      <div class="mt-7 grid items-start gap-6 lg:grid-cols-[1.1fr_1fr] lg:gap-x-12">
        <section aria-labelledby="privacy-promise" class="space-y-3 leading-relaxed text-slate-300">
          <h2 id="privacy-promise" class="text-xl font-semibold text-slate-100">站长的隐私承诺</h2>
          <p>站长承诺不人工查看你的对话、代码和模型回复。服务器仍会收到你发来的内容。本页无法独立核验运营者是否履行承诺。</p>
          <p>按公开源码的设计，此版本为所有用户默认开启 Chat、Responses、Messages、Images 和 Gemini 的服务端文本脱敏。命中的内容会被替换或拦截，未识别的内容可能发往模型供应商。</p>
          <p>默认脱敏范围为消息正文和图片提示词。即使消息附有图片或文件，正文仍会脱敏。图片 OCR 可按密钥单独开启，默认关闭。关闭时图片不脱敏。开启后仅检查上传的受支持图片，遮挡识别出的敏感文字，可能漏检。含远程图片或图片读取失败的请求会被拒绝。人脸和文件附件不受保护，文本文件内容、文件名和元数据可能原样发给模型供应商。</p>
          <p lang="en">By default, redaction covers message text and image prompts. We still redact the message text when you attach images or files. Image OCR is optional per API key and off by default. Images are not redacted when it is off. When on, it masks detected sensitive text only in supported image uploads and may miss some text. Requests with remote or unreadable images are rejected. Faces and file attachments are not protected. Text file contents, filenames and metadata may reach the model provider unchanged.</p>
        </section>
        <section aria-labelledby="privacy-limits" class="space-y-3 rounded-xl border border-slate-700 p-5 text-sm leading-relaxed text-slate-300">
          <h2 id="privacy-limits" class="text-lg font-semibold text-slate-100">使用须知与风险提示</h2>
          <p>自动脱敏无法保证 100% 识别和拦截，也可能误删或替换正常内容。执行模型生成的命令前，请核对参数。</p>
          <p>脱敏会用短标记替换识别出的文字。替换后，即使看起来是同一段对话，模型供应商也可能无法复用之前的提示词缓存。缓存命中率、Token 用量和费用都可能变化，请留意用量记录。</p>
        </section>
        <section aria-labelledby="local-privacy" class="rounded-xl border border-teal-300/20 bg-teal-300/5 p-5 lg:col-start-1 lg:row-start-3">
          <h2 id="local-privacy" class="text-lg font-semibold">先在自己的设备上脱敏</h2>
          <p class="mt-2 text-sm leading-relaxed text-slate-300">可选用开源工具 Magpie。开启脱敏，让客户端通过它连接本站，先用虚构信息测试。未命中的内容和其余上下文仍会发到本站。</p>
          <a href="https://github.com/yetone/Magpie/releases/latest" target="_blank" rel="noopener noreferrer"
            class="group mt-4 inline-flex min-h-11 items-center justify-center gap-2 rounded-lg bg-teal-200 px-4 text-sm font-semibold text-slate-950 hover:bg-teal-100 motion-safe:transition-colors">
            下载 Magpie
            <Icon name="externalLink" size="sm" class="motion-safe:transition-transform motion-safe:group-hover:-translate-y-0.5 motion-safe:group-hover:translate-x-0.5" aria-hidden="true" />
          </a>
          <span class="ml-3 inline-block text-xs text-slate-300">GitHub 官方发布页</span>
        </section>
        <section aria-labelledby="build-heading" class="min-w-0 space-y-4 rounded-xl border border-slate-700 bg-slate-900 p-5 text-sm leading-relaxed text-slate-300 lg:col-start-2 lg:row-span-3 lg:row-start-1 lg:self-stretch lg:p-6">
          <h2 id="build-heading" class="text-lg font-semibold text-slate-100">本站程序 · 服务端自报</h2>
          <p class="border-l-2 border-amber-300/70 pl-3 text-amber-100">本站线上启用状态未知。本页无法确认生产配置，也无法证明你的请求实际经过了脱敏。</p>
          <div role="status" class="space-y-1">
            <p v-if="!build?.matchedAt || !build.commit" class="font-semibold text-slate-100">版本 · 未核验</p>
            <div v-if="build?.matchedAt" class="space-y-1">
              <strong class="font-semibold text-teal-200">服务端自报 · 隔离验单摘要匹配</strong>
              <p>程序在启动时核对了隔离功能验单中的 SHA-256。</p>
              <time :datetime="build.matchedAt" class="block break-all font-mono text-xs">{{ build.matchedAt }}</time>
            </div>
            <p v-else>没有可核对的隔离验单匹配记录。</p>
          </div>
          <dl v-if="build?.commit || build?.digest" class="space-y-3 border-t border-slate-700 pt-3">
            <div v-if="build.commit">
              <dt class="text-xs text-slate-400">自报源码提交</dt>
              <dd>
                <a :href="`${repository}/commit/${build.commit}`" target="_blank" rel="noopener noreferrer"
                  class="group inline-flex max-w-full items-center gap-2 text-teal-200">
                  <span class="max-w-[20ch] break-all font-mono text-xs leading-relaxed underline underline-offset-4 sm:max-w-none">{{ build.commit }}</span>
                  <Icon name="externalLink" size="xs" class="shrink-0 motion-safe:transition-transform motion-safe:group-hover:scale-110" aria-hidden="true" />
                </a>
              </dd>
            </div>
            <div v-if="build.digest">
              <dt class="text-xs text-slate-400">自报程序 SHA-256</dt>
              <dd class="mt-1 max-w-[32ch] break-all font-mono text-xs leading-relaxed text-slate-200">{{ build.digest }}</dd>
            </div>
          </dl>
          <p v-if="build?.commit || build?.digest" class="text-xs leading-relaxed text-slate-400">源码提交和程序摘要均由本站提供，无法据此独立验证程序由该提交构建。</p>
        </section>
      </div>
      <h2 class="mt-10 border-t border-slate-800 pt-8 text-xl font-semibold">历史样本 · 隔离测试</h2>
      <p class="mt-2 text-sm leading-relaxed text-slate-300">以下为合成样本，单独展示历史测试结果。生产整栈 · 未检查。</p>
      <section aria-label="验证范围" class="mt-5 grid gap-5 sm:grid-cols-2 sm:gap-10">
        <article v-for="check in checks" :key="check.title">
          <p class="text-xs font-semibold" :class="check.confirmed ? 'text-teal-300' : 'text-amber-200'">{{ check.label }}</p>
          <h3 class="mt-1 text-lg font-semibold">{{ check.title }}</h3>
          <p class="mt-2 text-sm leading-relaxed text-slate-300">{{ check.detail }}</p>
        </article>
      </section>
      <section v-if="hasStack" aria-labelledby="stack-heading" class="mt-7 space-y-2 rounded-xl border border-slate-700 bg-slate-900 p-5 text-sm leading-relaxed text-slate-300">
        <h3 id="stack-heading" class="font-semibold text-slate-100">内置网关 · RC9 历史验单</h3>
        <p>两位模拟用户首批 10 次请求中，9 次脱敏转发，1 次拦截。另一次模拟上游故障触发重试，两次出站正文一致，只记了 1 条用量。</p>
        <p>Codex 和 Claude Code 完成流式回显和双轮工具调用。Claude Code 读取临时文件后，模拟上游收到的邮箱已被替换。</p>
        <p>策略表故障时返回 503，模拟上游收包为零。隔离环境备份恢复后策略和用量摘要一致。Nginx 访问和错误日志包括一次 502 故障。未检查生产备份或外部监控。</p>
        <details class="break-all text-xs text-slate-400">
          <summary class="cursor-pointer py-2 text-teal-200">查看被测程序与时间</summary>
          <p>{{ stack.tested_utc }} · {{ stack.migrations }} 项迁移</p>
          <p class="mt-1 font-mono">SHA-256 {{ stack.executable_sha256 }}</p>
        </details>
      </section>
      <section v-if="hasReceipt" aria-label="验单出处" class="mt-5 space-y-1 break-all text-xs leading-relaxed text-slate-400">
        <h3 class="text-sm font-medium text-slate-200">独立 Magpie 入口 · 历史模拟验单</h3>
        <p>测试时间（UTC） {{ evidence.run_at_utc }}</p>
        <p>被测代码提交 <span class="font-mono">{{ evidence.software.sub2api_commit }}</span></p>
        <p>Magpie 版本 {{ evidence.software.magpie_version }}</p>
      </section>
      <details class="mt-6 border-t border-slate-800 pt-3">
        <summary class="cursor-pointer py-3 font-medium text-teal-200">查看复跑方法</summary>
        <p class="break-words text-sm leading-relaxed text-slate-300">按
          <a :href="`${repository}/blob/dev/privacy-boundary-m0/tools/privacy-proof/chat-pilot.md`" target="_blank" rel="noopener noreferrer" class="text-teal-200 underline underline-offset-4">GitHub 验收说明</a>
          使用合成数据复跑。不要输入真实密钥或用户数据。本页不会向模型发送内容。</p>
      </details>
    </div>
  </main>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { readPublicBuild } from '@/features/privacy-proof/build'
import stack from '@/features/privacy-proof/stack.json'
import { completeMagpieCheck, completeStackCheck } from '@/features/privacy-proof/stack'
import evidence from '@/features/privacy-proof/evidence.json'

const repository = 'https://github.com/afrog8411-bit/sub2redact'
const build = ref<Awaited<ReturnType<typeof readPublicBuild>>>(null)
const controller = new AbortController()

onMounted(async () => {
  const timeout = window.setTimeout(() => controller.abort(), 5000)
  try {
    build.value = await readPublicBuild(controller.signal)
  } catch {
    // Unavailable endpoint or invalid JSON. Keep the historical samples independent.
    build.value = null
  } finally {
    window.clearTimeout(timeout)
  }
})
onUnmounted(() => controller.abort())

const hasStack = completeStackCheck(stack)
const hasReceipt = completeMagpieCheck(evidence)
const checks = [
  {
    title: '独立 Magpie · 出站脱敏',
    label: hasReceipt ? '模拟上游 · 已验证' : '模拟上游 · 无已发布验单',
    detail: hasReceipt
      ? '样例覆盖 Chat 普通请求和 SSE、经 Chat 转接的 Responses / Messages、文本工具结果及策略拦截。未覆盖原生协议、图片、附件或 WebSocket。'
      : '尚未生成已通过的出站测试记录。',
    confirmed: hasReceipt
  },
  {
    title: '内置网关 · 站内留存',
    label: hasStack ? '隔离整栈 · 已抽查' : '隔离整栈 · 未检查',
    detail: hasStack
      ? '在应用输出、PostgreSQL 数据导出、Redis 快照及追加日志和 Nginx 测试日志中未发现指定测试标记。这不保证其他内容没有留存。'
      : '没有完整的隔离检查记录。',
    confirmed: hasStack
  }
]
</script>

<style scoped>
:is(a, summary):focus-visible {
  outline: 2px solid #99f6e4;
  outline-offset: 4px;
  border-radius: 4px;
}

@media (prefers-reduced-motion: no-preference) {
  main > div { animation: proof-in 240ms cubic-bezier(.16, 1, .3, 1) both; }
  details[open] > p { animation: proof-in 160ms ease-out both; }
  @keyframes proof-in {
    from { opacity: 0; transform: translateY(5px); }
    to { opacity: 1; transform: translateY(0); }
  }
}
</style>

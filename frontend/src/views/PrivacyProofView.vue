<template>
  <main class="min-h-screen bg-slate-950 px-5 py-12 text-slate-100 sm:py-20">
    <div class="mx-auto max-w-4xl">
      <router-link to="/home" class="text-sm text-teal-300 hover:underline">← 返回首页 / Home</router-link>
      <p class="mt-12 text-xs font-bold uppercase tracking-widest text-teal-300">Sub2Redact / Privacy Proof</p>
      <h1 class="mt-4 text-4xl font-bold tracking-tight sm:text-6xl">隐私验单</h1>
      <p class="mt-5 max-w-2xl text-lg leading-relaxed text-slate-300">模型实际收到了什么？站内哪些地方查过原文？这两个问题分开验证。</p>
      <section aria-labelledby="privacy-promise" class="mt-8 space-y-3 leading-relaxed text-slate-300">
        <h2 id="privacy-promise" class="text-xl font-semibold text-slate-100">站长的隐私承诺</h2>
        <p>站长承诺不人工查看你的对话、代码和模型回复。服务器仍会收到你发来的内容。本页无法独立核验运营者是否履行承诺。</p>
        <p>按公开源码的设计，此版本为所有用户默认开启 Chat、Responses 和 Messages 的服务端文本脱敏。只有经过脱敏流程、且被规则识别的文本才会被替换或拦截。默认规则可能漏检。保护模式会拒绝图片、附件和未支持的请求。</p>
      </section>
      <section aria-labelledby="build-heading" class="mt-6 space-y-3 rounded-xl border border-amber-400/30 bg-amber-400/10 p-5 text-sm leading-relaxed text-amber-100">
        <h2 id="build-heading" class="text-lg font-semibold">本站程序 · 服务端自报</h2>
        <p>本站线上启用状态未知。本页无法确认生产配置，也无法证明你的请求实际经过了脱敏。</p>
        <div role="status" class="space-y-2">
          <p v-if="!build?.matchedAt || !build.commit" class="font-semibold">版本 · 未核验</p>
          <p v-if="build?.matchedAt">
            <strong>服务端自报 · 隔离验单摘要匹配</strong>。服务端在启动时核对了所加载的隔离功能验单与程序的 SHA-256。验单测试时间为
            <time :datetime="build.matchedAt" class="break-all">{{ build.matchedAt }}</time>。
          </p>
          <p v-else>没有可核对的隔离验单匹配记录。</p>
        </div>
        <dl v-if="build?.commit || build?.digest" class="space-y-2 text-slate-200">
          <div v-if="build.commit">
            <dt>自报源码提交</dt>
            <dd>
              <a :href="`${repository}/commit/${build.commit}`" target="_blank" rel="noopener noreferrer"
                class="break-all font-mono text-teal-200 underline underline-offset-4">{{ build.commit }} ↗</a>
            </dd>
          </div>
          <div v-if="build.digest">
            <dt>自报程序 SHA-256</dt>
            <dd class="break-all font-mono">{{ build.digest }}</dd>
          </div>
        </dl>
        <p>源码提交和程序摘要均由本站提供，无法据此独立验证程序由该提交构建。</p>
      </section>
      <section aria-labelledby="local-privacy" class="mt-6 rounded-2xl border border-teal-300/25 bg-teal-300/5 p-5">
        <h2 id="local-privacy" class="text-xl font-semibold">想在发送前先脱敏？</h2>
        <p class="mt-2 leading-relaxed text-slate-300">你可以在自己的设备上安装开源工具 Magpie，开启脱敏并让客户端通过它连接本站。先用虚构信息测试。未识别的内容和其余上下文仍会发到本站。</p>
        <a href="https://github.com/yetone/Magpie/releases/latest" target="_blank" rel="noopener noreferrer"
          class="mt-4 inline-flex rounded-lg bg-teal-300 px-4 py-2 text-sm font-semibold text-slate-950 hover:bg-teal-200 focus-visible:outline focus-visible:outline-offset-4 focus-visible:outline-teal-200">
          下载 Magpie（GitHub 官方发布页）↗
        </a>
      </section>
      <h2 class="mt-10 text-xl font-semibold">历史样本 · 隔离测试</h2>
      <p class="mt-2 leading-relaxed text-slate-300">以下记录来自合成数据测试，与本站自报的验单分开展示。生产整栈 · 未检查。</p>
      <section aria-label="验证范围" class="mt-4 grid gap-4 sm:grid-cols-2">
        <article v-for="check in checks" :key="check.title" class="rounded-2xl border border-slate-700 bg-slate-900 p-5">
          <p class="text-xs font-semibold tracking-wide" :class="check.confirmed ? 'text-teal-300' : 'text-amber-200'">{{ check.label }}</p>
          <h3 class="mt-3 text-xl font-semibold">{{ check.title }}</h3>
          <p class="mt-2 text-sm leading-relaxed text-slate-300">{{ check.detail }}</p>
        </article>
      </section>
      <section v-if="hasStack" aria-labelledby="stack-heading" class="mt-6 space-y-3 rounded-xl border border-slate-700 bg-slate-900 p-5 text-sm leading-relaxed text-slate-300">
        <h3 id="stack-heading" class="text-lg font-semibold text-slate-100">内置网关 · RC9 历史验单</h3>
        <p>两位模拟用户的首批请求中，9 次脱敏转发，1 次拦截。另一次模拟上游故障触发重试，两次出站正文一致，只记了 1 条用量。</p>
        <p>Codex 和 Claude Code 完成了流式回显和双轮工具调用。Claude Code 读取临时文件后，模拟上游收到的邮箱已被替换。</p>
        <p>策略表不可用时请求返回 503，模拟上游收到 0 次请求。隔离环境中的备份恢复后，策略和用量摘要一致。测试还检查了 Nginx 访问和错误日志，包括一次 502 故障。未检查生产备份或外部监控。</p>
        <details class="break-all text-xs text-slate-400">
          <summary class="cursor-pointer text-teal-200">查看被测程序与时间</summary>
          <p class="mt-2">{{ stack.tested_utc }} · {{ stack.migrations }} 项迁移</p>
          <p>SHA-256 {{ stack.executable_sha256 }}</p>
        </details>
      </section>
      <section v-if="hasReceipt" aria-label="验单出处" class="mt-6 space-y-2 break-all rounded-xl border border-slate-700 bg-slate-900 p-4 text-xs text-slate-300">
        <p>独立 Magpie 入口 · 历史模拟验单</p>
        <p>测试时间（UTC）：{{ evidence.run_at_utc }}</p>
        <p>被测代码提交：{{ evidence.software.sub2api_commit }}</p>
        <p>Magpie 版本：{{ evidence.software.magpie_version }}</p>
      </section>
      <section class="mt-10 border-t border-slate-700 pt-7">
        <details class="rounded-xl border border-slate-700 p-4">
          <summary class="cursor-pointer font-medium text-teal-200">查看复跑方法</summary>
          <p class="mt-3 break-words text-sm text-slate-300">在
            <a :href="repository" target="_blank" rel="noopener noreferrer" class="text-teal-200 underline underline-offset-4">GitHub 源码仓库 ↗</a>
            中按 tools/privacy-proof/chat-pilot.md 和 tools/privacy-proof/README.md 使用合成数据复跑。不要输入真实密钥或用户数据。本页不会向模型发送内容。</p>
        </details>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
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

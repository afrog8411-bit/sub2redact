<template>
  <main class="min-h-screen bg-slate-950 px-5 py-12 text-slate-100 sm:py-20">
    <div class="mx-auto max-w-4xl">
      <router-link to="/home" class="text-sm text-teal-300 hover:underline">← 返回首页 / Home</router-link>
      <p class="mt-12 text-xs font-bold uppercase tracking-widest text-teal-300">Sub2Redact / Privacy Proof</p>
      <h1 class="mt-4 text-4xl font-bold tracking-tight sm:text-6xl">隐私验单</h1>
      <p class="mt-5 max-w-2xl text-lg leading-relaxed text-slate-300">模型实际收到了什么？站内哪些地方查过原文？这两个问题分开验证。</p>
      <section aria-labelledby="privacy-promise" class="mt-8 space-y-3 leading-relaxed text-slate-300">
        <h2 id="privacy-promise" class="text-xl font-semibold text-slate-100">站长的隐私承诺</h2>
        <p>站长承诺不人工查看你的对话、代码和模型回复。服务器仍会收到你发来的内容，并在转发前自动处理。</p>
        <p>此版本为所有用户默认开启 Chat、Responses 和 Messages 的服务端文本脱敏。本站线上启用状态未知。只有经过脱敏流程、且被规则识别的文本才会被替换或拦截。默认规则可能漏检。保护模式会拒绝图片、附件和未支持的请求。</p>
      </section>
      <section aria-labelledby="local-privacy" class="mt-6 rounded-2xl border border-teal-300/25 bg-teal-300/5 p-5">
        <h2 id="local-privacy" class="text-xl font-semibold">想在发送前先脱敏？</h2>
        <p class="mt-2 leading-relaxed text-slate-300">你可以在自己的设备上安装开源工具 Magpie，开启脱敏并让客户端通过它连接本站。先用虚构信息测试。未识别的内容和其余上下文仍会发到本站。</p>
        <a href="https://github.com/yetone/Magpie/releases/latest" target="_blank" rel="noopener noreferrer"
          class="mt-4 inline-flex rounded-lg bg-teal-300 px-4 py-2 text-sm font-semibold text-slate-950 hover:bg-teal-200 focus-visible:outline focus-visible:outline-offset-4 focus-visible:outline-teal-200">
          下载 Magpie（GitHub 官方发布页）↗
        </a>
      </section>
      <p class="mt-6 rounded-xl border border-amber-400/30 bg-amber-400/10 p-4 text-sm text-amber-100" role="status">
        这页展示隔离测试证据，不代表这个站点的生产配置或真实用户流量已通过核验。
      </p>
      <section aria-label="验证范围" class="mt-8 grid gap-4 sm:grid-cols-3">
        <article v-for="check in checks" :key="check.title" class="rounded-2xl border border-slate-700 bg-slate-900 p-5">
          <p class="text-xs font-semibold tracking-wide" :class="check.confirmed ? 'text-teal-300' : 'text-amber-200'">{{ check.label }}</p>
          <h2 class="mt-3 text-xl font-semibold">{{ check.title }}</h2>
          <p class="mt-2 text-sm leading-relaxed text-slate-300">{{ check.detail }}</p>
        </article>
      </section>
      <section v-if="hasStack" aria-labelledby="stack-heading" class="mt-6 space-y-3 rounded-xl border border-slate-700 bg-slate-900 p-5 text-sm leading-relaxed text-slate-300">
        <h2 id="stack-heading" class="text-lg font-semibold text-slate-100">内置网关 · RC7 历史验单</h2>
        <p>两位模拟用户的首批请求中，9 次脱敏转发，1 次拦截。另一次模拟上游故障触发重试，两次出站正文一致，只记了 1 条用量。</p>
        <p>Codex 和 Claude Code 完成了流式回显和双轮工具调用。Claude Code 读取临时文件后，模拟上游收到的邮箱已被替换。</p>
        <p>测试中，策略表不可用时请求返回 503，模拟上游收到 0 次请求。测试使用合成内容，未检查生产备份或外部监控。</p>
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
          <p class="mt-3 text-sm text-slate-300">在代码仓库中按 tools/privacy-proof/chat-pilot.md 和 tools/privacy-proof/README.md 使用合成数据复跑。不要输入真实密钥或用户数据。本页不会向模型发送内容。</p>
        </details>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import stack from '@/features/privacy-proof/stack.json'
import { completeStackCheck } from '@/features/privacy-proof/stack'
import evidence from '@/features/privacy-proof/evidence.json'

const hasStack = completeStackCheck(stack)
const requiredCases = ['chat_json', 'chat_sse', 'responses_to_chat', 'messages_to_chat', 'tool_result_chat', 'explicit_block_no_egress']
const hasReceipt = computed(() =>
  evidence.environment === 'isolated_synthetic' &&
  evidence.egress.status === 'passed' &&
  evidence.egress.observation_point === 'loopback_mock_chat_completions' &&
  Boolean(evidence.run_at_utc && evidence.software.sub2api_commit && evidence.software.magpie_version) &&
  requiredCases.every(test => (evidence.egress.cases as string[]).includes(test))
)

const checks = computed(() => {
  const ready = hasReceipt.value
  return [
    {
      title: '出站脱敏',
      label: ready ? '模拟上游 · 已验证' : '模拟上游 · 无已发布验单',
      detail: ready
        ? '指定合成样例通过：Chat 普通请求和 SSE、经 Chat 转接的 Responses / Messages、文本工具结果以及策略拦截。'
        : '尚未生成已通过的出站测试记录。',
      confirmed: ready
    },
    {
      title: '站内留存',
      label: hasStack ? '隔离整栈 · 已抽查' : '隔离整栈 · 未检查',
      detail: hasStack
        ? '在应用输出、PostgreSQL 数据导出和 Redis 快照及追加日志中未发现指定测试标记。生产整栈 · 未检查。'
        : '没有完整的隔离检查记录。生产整栈 · 未检查。',
      confirmed: hasStack
    },
    {
      title: '线上部署',
      label: '版本 · 未核验',
      detail: '没有证据确认生产运行的镜像和策略对应这份测试。',
      confirmed: false
    }
  ]
})
</script>

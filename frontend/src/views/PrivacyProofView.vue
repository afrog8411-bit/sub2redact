<template>
  <main class="min-h-screen bg-slate-950 px-5 py-12 text-slate-100 sm:py-20">
    <div class="mx-auto max-w-4xl">
      <router-link to="/home" class="text-sm text-teal-300 hover:underline">← 返回首页 / Home</router-link>
      <p class="mt-12 text-xs font-bold uppercase tracking-widest text-teal-300">Sub2API / Privacy Proof</p>
      <h1 class="mt-4 text-4xl font-bold tracking-tight sm:text-6xl">隐私验单</h1>
      <p class="mt-5 max-w-2xl text-lg leading-relaxed text-slate-300">模型实际收到了什么？站内哪些地方查过原文？这两个问题分开验证。</p>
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
      <section v-if="hasReceipt" aria-label="验单出处" class="mt-6 space-y-2 break-all rounded-xl border border-slate-700 bg-slate-900 p-4 text-xs text-slate-300">
        <p>证据来源：隔离环境 · 模拟上游</p>
        <p>测试时间（UTC）：{{ evidence.run_at_utc }}</p>
        <p>被测代码提交：{{ evidence.software.sub2api_commit }}</p>
        <p>Magpie 版本：{{ evidence.software.magpie_version }}</p>
      </section>
      <section class="mt-10 border-t border-slate-700 pt-7">
        <h2 class="text-xl font-semibold">谁能看见原文？</h2>
        <p class="mt-3 max-w-2xl leading-relaxed text-slate-300">托管的脱敏入口会先收到原文。想让中转站也看不到原文，请在自己的设备上脱敏。直接走原入口、图片和附件也不在本页已验证的范围内。</p>
        <details class="mt-6 rounded-xl border border-slate-700 p-4">
          <summary class="cursor-pointer font-medium text-teal-200">查看复跑方法</summary>
          <p class="mt-3 text-sm text-slate-300">在代码仓库中按 tools/privacy-proof/README.md 使用合成数据复跑。不要输入真实密钥或用户数据。本页不会向模型发送内容。</p>
        </details>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import evidence from '@/features/privacy-proof/evidence.json'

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
      label: '整栈 · 未检查',
      detail: '工具已就绪。真实部署的日志、数据库、缓存和备份还没有跑完留存验收。',
      confirmed: false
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

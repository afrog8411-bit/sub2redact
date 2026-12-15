<template>
  <AppLayout>
    <p v-if="!session" role="alert" class="card p-5">{{ t('privacyCenter.sessionChanged') }}</p>
    <div v-else class="flex min-w-0 flex-col gap-5 text-gray-900 dark:text-dark-100">
      <PrivacyNotice />
      <section class="card p-5">
        <header class="flex flex-wrap items-center justify-between gap-3">
          <h2 class="font-semibold">{{ t('privacyCenter.period') }}</h2>
          <button class="btn btn-secondary btn-sm gap-2" :disabled="loading" @click="refresh">
            <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': loading }" />
            {{ t('common.refresh') }}
          </button>
        </header>
        <p v-if="loading" role="status" class="py-8 text-center">{{ t('common.loading') }}</p>
        <p v-else-if="!summary" role="alert" class="py-8 text-center">{{ t('privacyCenter.unavailable') }}</p>
        <p v-else-if="!summary.checked" role="status" class="py-8 text-center">{{ t('privacyCenter.empty') }}</p>
        <template v-else>
          <dl class="grid grid-cols-2 gap-5 py-6 md:grid-cols-5">
            <div v-for="key in metrics" :key="key">
              <dt class="text-sm text-gray-500 dark:text-dark-400">{{ t(`privacyCenter.${key}`) }}</dt>
              <dd class="mt-1 text-xl font-semibold tabular-nums">{{ format(summary, key) }}</dd>
            </div>
          </dl>
          <div class="overflow-x-auto">
            <table v-for="group in groups" :key="group.key" class="mb-4 w-full whitespace-nowrap text-right text-sm tabular-nums">
              <thead class="bg-gray-50 text-gray-600 dark:bg-dark-800 dark:text-dark-300">
                <tr>
                  <th scope="col" class="px-3 py-2 text-left">{{ t(`privacyCenter.${group.key}`) }}</th>
                  <th v-for="key in metrics" :key="key" scope="col" class="w-1/6 px-3 py-2 font-medium">
                    {{ t(`privacyCenter.${key}`) }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="row in group.rows" :key="row.label" class="border-b border-gray-100 dark:border-dark-700">
                  <th scope="row" class="px-3 py-2 text-left font-medium capitalize">{{ row.label }}</th>
                  <td v-for="key in metrics" :key="key" class="px-3 py-2">{{ format(row, key) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
        <div class="flex flex-wrap items-center justify-between gap-3 text-sm">
          <p class="text-gray-500 dark:text-dark-400">{{ t('privacyCenter.scope') }}</p>
          <router-link class="font-medium text-primary-600 hover:underline dark:text-primary-400" to="/privacy-proof">
            {{ t('privacyCenter.proof') }}
          </router-link>
        </div>
      </section>
      <section aria-labelledby="policy-title" class="card space-y-3 p-4 text-sm sm:p-5" :class="{ 'order-first': hasTarget }">
        <header class="flex items-center gap-2 sm:gap-3">
          <h2 id="policy-title" ref="policyTitle" tabindex="-1" class="mr-auto min-w-0 rounded text-base font-semibold focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2">{{ t('privacyCenter.policies') }}</h2>
          <router-link v-if="hasTarget" to="/privacy" class="shrink-0 text-xs text-primary-600 hover:underline dark:text-primary-400 sm:text-sm">
            {{ t('privacyCenter.showAll') }}
          </router-link>
          <button class="btn btn-secondary btn-sm group shrink-0 gap-2 max-sm:min-h-10 max-sm:min-w-10 max-sm:px-2" :disabled="policyBusy"
            :aria-label="t('common.refresh')" :title="t('common.refresh')" @click="reloadPolicies">
            <Icon name="refresh" size="sm" aria-hidden="true" :class="policyBusy ? 'motion-safe:animate-spin' : 'motion-safe:transition-transform motion-safe:group-hover:rotate-45'" />
            <span class="hidden sm:inline">{{ t('common.refresh') }}</span>
          </button>
        </header>
        <p v-if="visiblePolicies.length" class="text-gray-600 dark:text-dark-300">{{ t('privacyCenter.policyHint') }}</p>
        <p v-if="saveError" role="alert" class="text-red-600 dark:text-red-400">{{ t(`privacyCenter.${saveError}`) }}</p>
        <p v-if="savingId !== undefined" role="status">{{ t('common.saving') }}</p>
        <p v-else-if="policyBusy" role="status">{{ t('common.loading') }}</p>
        <p v-else-if="!policies" role="alert">{{ t('privacyCenter.policyLoadFailed') }}</p>
        <template v-if="policies">
          <p v-if="hasTarget && !visiblePolicies.length" role="alert">{{ t('privacyCenter.keyNotFound') }}</p>
          <p v-else-if="!visiblePolicies.length">{{ t('privacyCenter.noKeys') }}</p>
          <template v-else>
            <p v-if="!policies.enhancedAvailable" class="text-amber-700 dark:text-amber-400">
              {{ t('privacyCenter.enhancedUnavailable') }}
            </p>
            <p v-if="!policies.imageOcrAvailable && visiblePolicies.some(key => key.image_ocr)" class="text-amber-700 dark:text-amber-400">
              {{ t('privacyCenter.imageOcrUnavailable') }}
            </p>
            <ul class="max-h-80 divide-y divide-gray-100 overflow-y-auto dark:divide-dark-700">
              <li v-for="key in visiblePolicies" :key="key.id" class="flex flex-wrap items-center justify-between gap-2 py-2"
                :class="{ 'rounded-lg bg-primary-50 px-3 dark:bg-primary-900/20': hasTarget }">
                <span :id="`policy-${key.id}`" class="min-w-0 break-all font-medium">
                  {{ key.name }} <span class="text-gray-500 dark:text-dark-400">#{{ key.id }}</span>
                </span>
                <div role="group" :aria-labelledby="`policy-${key.id}`" class="flex flex-wrap gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-800">
                  <button v-for="mode in modes" :key="mode" :aria-pressed="key.mode === mode"
                    class="min-h-9 rounded-md px-3 py-1.5 font-medium focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 motion-safe:transition-colors"
                    :class="key.mode === mode ? 'bg-white shadow-sm dark:bg-dark-600' : 'text-gray-600 enabled:hover:text-primary-600 disabled:opacity-50 dark:text-dark-300'"
                    :disabled="policyBusy || key.mode === mode || (mode === 'enhanced' && !policies.enhancedAvailable)"
                    @click="savePolicy(key, mode)">
                    {{ t(`privacyCenter.${mode}`) }}
                  </button>
                </div>
                <button v-if="key.image_ocr === true || (policies.imageOcrAvailable && key.image_ocr === false)"
                  type="button" role="switch" :aria-checked="key.image_ocr" :aria-describedby="`policy-${key.id}`"
                  class="group flex min-h-10 items-center gap-2 rounded-lg px-2 font-medium focus-visible:outline-primary-500 disabled:opacity-60"
                  :disabled="policyBusy" @click="savePolicy(key, key.mode, !key.image_ocr)">
                  {{ t('privacyCenter.imageOcr') }}
                  <span aria-hidden="true" class="rounded-full p-0.5 w-9"
                    :class="key.image_ocr ? 'bg-teal-600' : 'bg-gray-400 dark:bg-gray-600'">
                    <span class="block h-4 w-4 rounded-full bg-white motion-safe:transition-transform" :class="{ 'translate-x-4': key.image_ocr }" />
                  </span>
                </button>
              </li>
            </ul>
          </template>
        </template>
      </section>
      <PrivacyPreview v-if="visiblePolicies.length" :keys="visiblePolicies" :session="session" :busy="policyBusy" />
      <section class="card flex flex-wrap items-center justify-between gap-4 p-5">
        <div>
          <h2 class="font-semibold">{{ t('privacyCenter.local') }}</h2>
          <p class="mt-2 text-sm text-gray-500 dark:text-dark-400">{{ t('privacyCenter.localHint') }}</p>
        </div>
        <a class="btn btn-secondary gap-2" href="https://github.com/yetone/Magpie/releases/latest"
          target="_blank" rel="noopener noreferrer">
          {{ t('privacyCenter.download') }} <Icon name="externalLink" size="sm" />
        </a>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import PrivacyPreview from '@/components/privacy/PrivacyPreview.vue'
import PrivacyNotice from '@/components/privacy/PrivacyNotice.vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { apiClient } from '@/api/client'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { modes, useKeyPolicies, type KeyPolicy, type Mode } from '@/components/privacy/useKeyPolicies'

const metrics = ['checked', 'masked', 'blocked', 'items', 'avg_ms'] as const
type Metric = typeof metrics[number]
type Counts = Record<Metric, number>
interface Summary extends Counts {
  daily: (Counts & { date: string })[]
  protocols: (Counts & { protocol: string })[]
}

const { t, locale } = useI18n()
const route = useRoute()
const { session, policies, policyLoading, refreshPolicies } = useKeyPolicies()
const hasTarget = computed(() => route.query.key_id !== undefined)
const visiblePolicies = computed(() => {
  if (!policies.value) return []
  const id = route.query.key_id
  if (id === undefined) return Array.from(policies.value.byId.values())
  if (typeof id !== 'string' || !/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id))) return []
  const key = policies.value.byId.get(Number(id))
  return key ? [key] : []
})
const policyTitle = ref<HTMLElement>()
function focusTarget() {
  if (hasTarget.value) policyTitle.value?.focus({ preventScroll: true })
}
onMounted(focusTarget)
watch(() => route.query.key_id, focusTarget, { flush: 'post' })
const summary = ref<Summary>()
const loading = ref(true)
const groups = computed(() => summary.value ? [
  { key: 'protocols', rows: summary.value.protocols.map(row => ({ ...row, label: row.protocol })) },
  { key: 'daily', rows: summary.value.daily.map(row => ({ ...row, label: row.date })) }
] : [])

function format(row: Counts, key: Metric) {
  if (key === 'avg_ms' && !row.checked) return '—'
  const value = row[key].toLocaleString(locale.value)
  return key === 'avg_ms' ? `${value} ms` : value
}

async function refresh() {
  const signal = session.value
  if (!signal || signal.aborted) return
  loading.value = true
  try {
    const { data } = await apiClient.get<Summary>('/privacy/summary', { signal })
    if (!signal.aborted) summary.value = data
  } catch {
    if (!signal.aborted) summary.value = undefined
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

const savingId = ref<number>()
const policyBusy = computed(() => policyLoading.value || savingId.value !== undefined)
const saveError = ref<'policyConflict' | 'policySaveFailed'>()

function reloadPolicies() {
  saveError.value = undefined
  void refreshPolicies()
}

async function savePolicy(key: KeyPolicy, mode: Mode, imageOcr?: boolean) {
  const signal = session.value
  const current = policies.value
  if (!signal || signal.aborted || policyBusy.value || current?.byId.get(key.id) !== key) return
  if (imageOcr === undefined) {
    if (key.mode === mode || (mode === 'enhanced' && !current.enhancedAvailable)) return
  } else if (key.image_ocr === undefined || key.image_ocr === imageOcr || (imageOcr && !current.imageOcrAvailable)) return
  savingId.value = key.id
  saveError.value = undefined
  try {
    await apiClient.put(`/privacy/policies/${key.id}`, { mode, version: key.version, ...(imageOcr === undefined ? {} : { image_ocr: imageOcr }) }, { signal })
  } catch (error) {
    if (signal.aborted) return
    saveError.value = (error as { status?: number })?.status === 409 ? 'policyConflict' : 'policySaveFailed'
  }
  if (signal.aborted) return
  await refreshPolicies()
  if (!signal.aborted) savingId.value = undefined
}

watch(session, signal => {
  summary.value = undefined
  savingId.value = undefined
  saveError.value = undefined
  if (!signal) return
  void refresh()
  void refreshPolicies()
}, { immediate: true, flush: 'sync' })
</script>

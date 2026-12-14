<template>
  <AppLayout>
    <div class="space-y-5 text-gray-900 dark:text-dark-100">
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
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'

const metrics = ['checked', 'masked', 'blocked', 'items', 'avg_ms'] as const
type Metric = typeof metrics[number]
type Counts = Record<Metric, number>
interface Summary extends Counts {
  daily: (Counts & { date: string })[]
  protocols: (Counts & { protocol: string })[]
}

const { t, locale } = useI18n()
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
  loading.value = true
  try {
    const { data } = await apiClient.get<Summary>('/privacy/summary')
    summary.value = data
  } catch {
    summary.value = undefined
  } finally {
    loading.value = false
  }
}
onMounted(refresh)
</script>

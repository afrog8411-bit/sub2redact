<template>
  <section aria-labelledby="preview-title" class="card space-y-3 p-4 text-sm sm:p-5">
    <h2 id="preview-title" class="text-base font-semibold">{{ t('privacyCenter.preview.title') }}</h2>
    <p id="preview-hint" class="text-gray-600 dark:text-dark-300">{{ t('privacyCenter.preview.hint') }}</p>
    <label class="block font-medium">
      {{ t('privacyCenter.preview.key') }}
      <select v-model="keyId" class="input mt-1 w-full sm:max-w-sm sm:block">
        <option v-for="key in keys" :key="key.id" :value="key.id">
          {{ key.name }} #{{ key.id }} · {{ t(`privacyCenter.${key.mode}`) }}
        </option>
      </select>
    </label>
    <label class="block font-medium">
      {{ t('privacyCenter.preview.sample') }}
      <textarea :value="sample" rows="3" autocomplete="off" spellcheck="false" class="input mt-1 block w-full resize-y"
        aria-describedby="preview-hint preview-count" :aria-invalid="tooLong"
        @input="sample = ($event.target as HTMLTextAreaElement).value" />
    </label>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span id="preview-count" class="tabular-nums" :class="{ 'text-red-600 dark:text-red-400': tooLong }">
        {{ t('privacyCenter.preview.bytes', { count: bytes, limit }) }}
      </span>
      <button type="button" class="btn btn-primary btn-sm" :disabled="!canRun" @click="run">
        {{ pending ? t('common.loading') : t('privacyCenter.preview.run') }}
      </button>
    </div>
    <p v-if="failed" role="alert" class="text-red-600 dark:text-red-400">{{ t('privacyCenter.preview.failed') }}</p>
    <div role="status">
      <template v-if="result">
        <p class="font-medium">{{ t(`privacyCenter.preview.${result.action}`, { count: result.items }) }}</p>
        <pre v-if="result.action !== 'blocked'" class="mt-2 max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-gray-50 p-3 dark:bg-dark-800">{{ result.text }}</pre>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import type { KeyPolicy } from './useKeyPolicies'

interface Preview {
  action: 'masked' | 'checked' | 'blocked'
  text: string
  items: number
}

const props = defineProps<{ keys: KeyPolicy[]; session: AbortSignal; busy: boolean }>()
const { t } = useI18n()
const limit = 4096
const keyId = ref(props.keys[0]?.id)
const sample = ref('alex@example.com')
const bytes = computed(() => new TextEncoder().encode(sample.value).length)
const tooLong = computed(() => bytes.value > limit)
const pending = shallowRef<AbortController>()
const failed = ref(false)
const result = ref<Preview>()
const canRun = computed(() => !props.busy && !pending.value && !tooLong.value &&
  !!sample.value.trim() && props.keys.some(key => key.id === keyId.value))

function invalidate() {
  pending.value?.abort()
  pending.value = undefined
  failed.value = false
  result.value = undefined
}

watch(() => props.keys, keys => {
  if (!keys.some(key => key.id === keyId.value)) keyId.value = keys[0]?.id
})
watch([sample, keyId, () => props.keys, () => props.busy], invalidate, { flush: 'sync' })
watch(() => props.session, (session, previous, cleanup) => {
  if (previous) sample.value = ''
  session.addEventListener('abort', invalidate)
  cleanup(() => session.removeEventListener('abort', invalidate))
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(invalidate)

async function run() {
  const session = props.session
  if (session.aborted || !canRun.value) return
  invalidate()
  const request = new AbortController()
  pending.value = request
  const { signal } = request
  try {
    const { data } = await apiClient.post<Preview>('/privacy/preview', { key_id: keyId.value, text: sample.value }, { signal })
    if (signal.aborted || session.aborted) return
    if (!['masked', 'checked', 'blocked'].includes(data?.action) || typeof data.text !== 'string' ||
        !Number.isSafeInteger(data.items) || data.items < 0) {
      failed.value = true
      return
    }
    result.value = data
  } catch {
    if (!signal.aborted && !session.aborted) failed.value = true
  } finally {
    if (pending.value === request) pending.value = undefined
  }
}
</script>

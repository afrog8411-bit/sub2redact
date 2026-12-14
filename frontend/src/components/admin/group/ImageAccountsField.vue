<template>
  <fieldset class="mb-4 space-y-2">
    <legend class="input-label">{{ t('admin.groups.imagePricing.dedicatedAccounts') }}</legend>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.imagePricing.dedicatedHint') }}</p>
    <div v-if="modelValue.length" class="flex flex-wrap gap-2">
      <button v-for="id in modelValue" :key="id" type="button"
        class="inline-flex items-center gap-1 rounded-full bg-primary-100 px-2.5 py-1 text-xs text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        :data-testid="`image-remove-${id}`" :aria-label="`${t('common.remove')} #${id}`"
        @click="emit('update:modelValue', modelValue.filter(other => other !== id))">
        {{ names[id] }} #{{ id }} <Icon name="x" size="xs" />
      </button>
    </div>
    <div @focusout="closeIfOutside" @keydown.esc.stop="open = false">
      <input v-model="query" type="search" class="input text-sm" data-testid="image-account-search"
        :placeholder="t('admin.groups.codexModelsManifest.searchPlaceholder')"
        :aria-label="t('admin.groups.imagePricing.dedicatedAccounts')"
        @input="search" @focus="search" @click="!open && search()" @keydown.enter.prevent="search" />
      <div v-if="open" class="mt-1 max-h-44 overflow-y-auto rounded-lg border dark:border-dark-600" aria-live="polite">
        <p v-if="loading || failed || !results.length" class="px-3 py-2 text-sm text-gray-500">
          {{ t(loading ? 'common.loading' : failed ? 'admin.groups.imagePricing.searchFailed' : 'admin.groups.codexModelsManifest.searchEmpty') }}
        </p>
        <button v-for="account in results" :key="account.id" type="button"
          :data-testid="`image-add-${account.id}`" :disabled="modelValue.includes(account.id)"
          class="block w-full px-3 py-2 text-left text-sm hover:bg-gray-100 disabled:opacity-50 dark:hover:bg-dark-700"
          @mousedown.prevent @click="select(account)">
          {{ account.name }} <span class="ml-1 text-xs text-gray-500">#{{ account.id }}</span>
        </button>
      </div>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import Icon from '@/components/icons/Icon.vue'
import { useKeyedDebouncedSearch } from '@/composables/useKeyedDebouncedSearch'

type Choice = { id: number; name: string }
const props = defineProps<{ groupId: number; modelValue: number[] }>()
const emit = defineEmits<{ (event: 'update:modelValue', ids: number[]): void }>()
const { t } = useI18n()
const query = ref('')
const names = ref<Record<number, string>>({})
const results = ref<Choice[]>([])
const open = ref(false)
const loading = ref(false)
const failed = ref(false)
const runner = useKeyedDebouncedSearch<Choice[]>({
  search: async (keyword, { signal }) => {
    const { items } = await adminAPI.accounts.list(1, 20, {
      platform: 'openai', group: String(props.groupId), search: keyword, lite: 'true'
    }, { signal })
    return items.map(({ id, name }) => ({ id, name }))
  },
  onSuccess: (_, items) => {
    results.value = items
    for (const item of items) names.value[item.id] = item.name
    loading.value = false
  },
  onError: () => { loading.value = false; failed.value = true }
})
function search() {
  open.value = true
  loading.value = true
  failed.value = false
  results.value = []
  runner.trigger('images', query.value.trim())
}
function select(account: Choice) {
  emit('update:modelValue', [...props.modelValue, account.id])
  query.value = ''
  open.value = false
}
function closeIfOutside(event: FocusEvent) {
  if (!(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) open.value = false
}
</script>

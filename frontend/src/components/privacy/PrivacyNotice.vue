<template>
  <aside
    role="note"
    :aria-label="t('privacyCenter.noticeTitle')"
    class="flex min-w-0 items-start gap-3 rounded-xl border border-teal-200 bg-teal-50/80 px-4 py-3 text-left text-sm leading-6 text-slate-700 dark:border-teal-800 dark:bg-teal-950/30 dark:text-slate-200"
  >
    <Icon name="shield" class="mt-1 shrink-0 text-teal-700 dark:text-teal-300" aria-hidden="true" />
    <div class="min-w-0">
      <p>
        <strong class="mr-2 text-teal-900 dark:text-teal-200">{{ t('privacyCenter.noticeTitle') }}</strong>
        {{ t('privacyCenter.noticeRisk') }}
      </p>
      <p>{{ t('privacyCenter.mediaScope') }}</p>
      <p>
        {{ t('privacyCenter.noticeCache') }}
        <a class="font-medium text-teal-800 underline underline-offset-4 dark:text-teal-300" href="/privacy-proof">{{ t('privacyCenter.noticeMore') }}</a>
      </p>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
</script>

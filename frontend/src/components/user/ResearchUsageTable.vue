<template>
  <div class="overflow-x-auto">
    <table class="w-full min-w-[36rem] text-left text-sm">
      <thead>
        <tr>
          <th scope="col">{{ tr('date') }}</th>
          <th v-if="showMember" scope="col">{{ tr('member') }}</th>
          <th scope="col">{{ tr('model') }}</th>
          <th scope="col">{{ tr('keyName') }}</th>
          <th scope="col">Token</th>
          <th scope="col">{{ tr('usageCost') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="row.id">
          <td>{{ beijingTime(row.created_at) }}</td>
          <td v-if="showMember">{{ row.member }}</td>
          <td class="font-medium">{{ row.model }}</td>
          <td>{{ row.key_name || '—' }}</td>
          <td class="tabular-nums">
            <template v-if="row.total_tokens != null">
              <span class="font-medium">{{ count.format(row.total_tokens) }}</span>
              <span class="mt-0.5 flex flex-wrap gap-x-2 text-xs text-gray-500 dark:text-dark-400">
                <span v-if="row.input_tokens != null">{{ tr('inputTokens') }} {{ count.format(row.input_tokens) }}</span>
                <span v-if="row.output_tokens != null">{{ tr('outputTokens') }} {{ count.format(row.output_tokens) }}</span>
                <span v-if="row.cache_read_tokens">{{ tr('cacheReadTokens') }} {{ count.format(row.cache_read_tokens) }}</span>
                <span v-if="row.cache_creation_tokens">{{ tr('cacheCreationTokens') }} {{ count.format(row.cache_creation_tokens) }}</span>
              </span>
            </template>
            <span v-else class="text-xs text-gray-500 dark:text-dark-400">{{ tr('missingTokens') }}</span>
            <span v-if="row.image_count" class="block text-xs text-gray-500 dark:text-dark-400">
              {{ t('researchWorkspace.imageCount', { count: count.format(row.image_count) }) }}
            </span>
          </td>
          <td class="whitespace-nowrap tabular-nums">{{ cost.format(row.amount) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ResearchCharge } from '@/api/researchWorkspaces'

defineProps<{ rows: ResearchCharge[]; showMember?: boolean }>()

const { t } = useI18n()
const tr = (key: string) => t('researchWorkspace.' + key)
const count = new Intl.NumberFormat()
const cost = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
const date = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai', dateStyle: 'short', timeStyle: 'medium' })
const beijingTime = (value: string) => date.format(new Date(value))
</script>

<style scoped>
th {
  @apply whitespace-nowrap bg-gray-50 px-4 py-2 text-xs font-medium text-gray-600 dark:bg-dark-800 dark:text-dark-300;
}
td {
  @apply border-t border-gray-100 px-4 py-2.5 dark:border-dark-700;
}
</style>

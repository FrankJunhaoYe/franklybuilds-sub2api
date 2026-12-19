<template>
  <div class="space-y-6">
    <section
      v-for="{ key, cards } in sections"
      :key="key"
      :aria-labelledby="`${id}-${key}`"
      class="min-w-0"
    >
      <div class="mb-3 flex items-center gap-2">
        <h3 :id="`${id}-${key}`" class="text-base font-semibold text-gray-900 dark:text-gray-100">
          {{ t(`channelStatus.sections.${key}`) }}
        </h3>
        <span class="text-sm tabular-nums text-gray-500 dark:text-dark-400">{{ cards.length }}</span>
        <div class="ml-1 h-px flex-1 bg-gray-200 dark:bg-dark-700" aria-hidden="true"></div>
      </div>
      <div class="monitor-card-grid grid min-w-0 gap-5">
        <slot :cards="cards" />
      </div>
    </section>
  </div>
</template>

<script setup lang="ts" generic="T">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  items: T[]
  provider: (item: T) => string
}>()
defineSlots<{ default(props: { cards: T[] }): unknown }>()

const id = useId()
const { t } = useI18n()
const order = ['anthropic', 'openai', 'other'] as const
const sections = computed(() => {
  const groups: Record<typeof order[number], T[]> = { anthropic: [], openai: [], other: [] }
  for (const item of props.items) {
    const platform = props.provider(item)?.trim().toLowerCase()
    if (platform === 'anthropic' || platform === 'claude') groups.anthropic.push(item)
    else if (platform === 'openai') groups.openai.push(item)
    else groups.other.push(item)
  }
  return order.map(key => ({ key, cards: groups[key] })).filter(section => section.cards.length)
})
</script>

<style scoped>
.monitor-card-grid {
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 18rem), 1fr));
}
</style>

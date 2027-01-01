<template>
  <BaseDialog :show="true" :title="tr('title')" width="wide" @close="close">
    <form class="space-y-4" @submit.prevent="review">
      <div class="grid gap-4 sm:grid-cols-3">
        <div class="min-w-0 sm:col-span-2">
          <label class="input-label" for="rebate-group">{{ tr('group') }}</label>
          <select id="rebate-group" v-model.number="groupId" class="input" required>
            <option value="" disabled>{{ tr('select') }}</option>
            <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
          </select>
        </div>
        <div>
          <label class="input-label" for="rebate-percent">{{ tr('rate') }}</label>
          <input id="rebate-percent" v-model.number="percent" type="number" class="input"
            min="0.01" max="100" step="0.01" required placeholder="0.01 – 100" />
        </div>
      </div>
      <div class="grid gap-4 sm:grid-cols-2">
        <div class="min-w-0">
          <div class="flex items-baseline justify-between gap-2">
            <label class="input-label" for="rebate-start">{{ tr('start') }}</label>
            <label class="flex items-center gap-1.5 text-xs text-gray-600 dark:text-gray-300">
              <input v-model="immediate" type="checkbox" />{{ tr('now') }}
            </label>
          </div>
          <input id="rebate-start" v-model="start" class="input min-w-0 disabled:opacity-50"
            type="datetime-local" :disabled="immediate" :required="!immediate" />
        </div>
        <div class="min-w-0">
          <label class="input-label" for="rebate-end">{{ tr('end') }}</label>
          <input id="rebate-end" v-model="end" type="datetime-local" class="input min-w-0" required />
        </div>
      </div>
      <div class="space-y-1 text-sm text-gray-500 dark:text-gray-400">
        <p>{{ t('admin.groups.rebate.timezone', { zone }) }}</p>
        <p>{{ tr('rule') }}</p>
      </div>
      <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <div class="flex justify-end">
        <button class="btn btn-primary" type="submit" :disabled="saving || loading || !groups.length">
          {{ tr('create') }}
        </button>
      </div>
    </form>

    <section class="mt-5 border-t border-gray-200 pt-4 dark:border-dark-600">
      <div class="mb-2 flex items-center justify-between">
        <h4 class="font-semibold text-gray-900 dark:text-gray-100">{{ tr('history') }}</h4>
        <button class="btn btn-secondary btn-sm" :disabled="loading || saving" @click="load">
          {{ t('common.refresh') }}
        </button>
      </div>
      <p v-if="!items.length && !loading && !error" class="py-5 text-center text-sm text-gray-500">{{ tr('empty') }}</p>
      <article v-for="item in items" :key="item.id" class="space-y-2 border-b border-gray-100 py-4 text-sm last:border-0 dark:border-dark-700">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <strong class="break-all text-gray-900 dark:text-gray-100">{{ item.group_name }} · {{ item.percent }}%</strong>
          <div class="flex items-center gap-3">
            <span :class="item.status === 'active' ? 'text-green-600 dark:text-green-400' : 'text-gray-500'">
              {{ tr(item.status) }}
            </span>
            <button v-if="item.status === 'scheduled'" class="text-primary-600 dark:text-primary-400"
              :disabled="saving || loading" @click="cancelItem = item">{{ tr('cancel') }}</button>
          </div>
        </div>
        <p class="text-xs text-gray-500">#{{ item.id }} · {{ date(item.starts_at) }} – {{ date(item.ends_at) }}</p>
        <dl v-if="item.status !== 'canceled'" class="grid grid-cols-2 gap-2 tabular-nums sm:grid-cols-4">
          <div><dt class="input-hint">{{ tr('wallets') }}</dt><dd>{{ item.wallets }}</dd></div>
          <div><dt class="input-hint">{{ tr('charged') }}</dt><dd>{{ money(item.charged) }}</dd></div>
          <div><dt class="input-hint">{{ tr('expected') }}</dt><dd>{{ money(item.expected) }}</dd></div>
          <div><dt class="input-hint">{{ tr('paid') }}</dt><dd>{{ money(item.paid) }}</dd></div>
        </dl>
        <p v-if="item.skipped" class="text-amber-700 dark:text-amber-400">{{ t('admin.groups.rebate.skipped', { count: item.skipped }) }}</p>
      </article>
    </section>
  </BaseDialog>
  <ConfirmDialog :show="!!pending" :title="tr('confirm')" :message="summary" :danger="false"
    @confirm="submit" @cancel="pending = null" />
  <ConfirmDialog :show="!!cancelItem" :title="tr('cancel')" :message="cancelMessage"
    @confirm="cancelCampaign" @cancel="cancelItem = null" />
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { groupRebates, type GroupRebate, type GroupRebateInput } from '@/api/admin/groupRebates'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { useAppStore } from '@/stores/app'
import type { AdminGroup } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'

const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const app = useAppStore()
const tr = (key: string) => t('admin.groups.rebate.' + key)
const groups = ref<AdminGroup[]>([])
const items = ref<GroupRebate[]>([])
const groupId = ref<number | ''>('')
const percent = ref<number | ''>('')
const start = ref('')
const end = ref('')
const immediate = ref(false)
const pending = ref<GroupRebateInput | null>(null)
const cancelItem = ref<GroupRebate | null>(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
const date = (iso: string) => new Date(iso).toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' })
const money = (n: number) => n.toLocaleString(locale.value, { minimumFractionDigits: 2, maximumFractionDigits: 8 })
const summary = computed(() => pending.value ? t('admin.groups.rebate.summary', {
  group: groups.value.find(g => g.id === pending.value?.group_id)?.name ?? '',
  percent: pending.value.percent, start: pending.value.starts_at ? date(pending.value.starts_at) : tr('now'),
  end: date(pending.value.ends_at), zone
}) : '')
const cancelMessage = computed(() => cancelItem.value ? t('admin.groups.rebate.cancelMessage', {
  group: cancelItem.value.group_name, id: cancelItem.value.id
}) : '')

function message(e: unknown) {
  const reason = (e as { reason?: string } | null)?.reason
  if (reason === 'REBATE_OVERLAP') return tr('overlap')
  if (reason === 'REBATE_NOT_SCHEDULED') return tr('notScheduled')
  if (reason === 'INVALID_REBATE_TIME') return tr('invalidTime')
  if (reason === 'INVALID_REBATE_RATE' || reason === 'INVALID_REBATE_GROUP') return tr('invalid')
  return extractApiErrorMessage(e, tr('failed'))
}
function close() {
  if (!saving.value && !pending.value && !cancelItem.value) emit('close')
}
function review() {
  error.value = ''
  const from = immediate.value ? new Date() : new Date(start.value)
  const until = new Date(end.value)
  if (!groupId.value || !percent.value || percent.value <= 0 || percent.value > 100) {
    error.value = tr('invalid')
    return
  }
  if (!(until > from) || (!immediate.value && from.getTime() <= Date.now())) {
    error.value = tr('invalidTime')
    return
  }
  pending.value = { group_id: groupId.value, percent: percent.value,
    starts_at: immediate.value ? null : from.toISOString(), ends_at: until.toISOString() }
}
async function load() {
  loading.value = true
  error.value = ''
  try {
    const [available, campaigns] = await Promise.all([adminAPI.groups.getAll(), groupRebates.list()])
    groups.value = available.filter(g => g.status === 'active' && g.subscription_type === 'standard')
    items.value = campaigns
  } catch (e) {
    error.value = message(e)
  } finally {
    loading.value = false
  }
}
async function submit() {
  if (!pending.value || saving.value) return
  const input = pending.value
  pending.value = null
  saving.value = true
  try {
    await groupRebates.create(input)
    app.showSuccess(tr('created'))
    start.value = ''
    end.value = ''
    percent.value = ''
    immediate.value = false
    await load()
  } catch (e) {
    error.value = message(e)
  } finally {
    saving.value = false
  }
}
async function cancelCampaign() {
  if (!cancelItem.value || saving.value) return
  const item = cancelItem.value
  cancelItem.value = null
  saving.value = true
  try {
    await groupRebates.cancel(item.id)
    app.showSuccess(tr('canceled'))
    await load()
  } catch (e) {
    error.value = message(e)
  } finally {
    saving.value = false
  }
}
onMounted(load)
</script>

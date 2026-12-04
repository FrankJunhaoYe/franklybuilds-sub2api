<template>
  <section class="card space-y-3 p-4" :aria-label="t('researchWorkspace.keys')">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="font-semibold">{{ t('researchWorkspace.keys') }}</h2>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || busy" @click="load">
          {{ t('common.refresh') }}
        </button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="loading || busy || !data?.groups.length" @click="openEditor()">
          {{ t('keys.createKey') }}
        </button>
      </div>
    </div>

    <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    <p v-if="loading && !data" class="text-sm text-gray-500 dark:text-dark-400" role="status">{{ t('common.loading') }}</p>
    <template v-if="data">
      <p v-if="!data.groups.length" class="text-sm text-gray-500 dark:text-dark-400">{{ t('researchWorkspace.noGroups') }}</p>
      <p v-else-if="!data.keys.length" class="text-sm text-gray-500 dark:text-dark-400">{{ t('researchWorkspace.noKeys') }}</p>
      <ul v-if="data.keys.length" class="divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="key in data.keys" :key="key.id" class="space-y-2 py-3">
          <div class="flex flex-wrap items-start justify-between gap-2">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <span class="break-all font-medium">{{ key.name }}</span>
                <span class="badge" :class="key.status === 'active' ? 'badge-success' : 'badge-gray'">
                  {{ statusLabel(key.status) }}
                </span>
              </div>
              <p class="mt-0.5 break-words text-sm text-gray-500 dark:text-dark-400">
                {{ groupNames.get(key.group_id ?? 0) ?? t('researchWorkspace.keyGroupUnavailableShort') }}
              </p>
            </div>
            <div class="flex flex-wrap gap-2">
              <button v-if="key.status !== 'disabled'" type="button" class="btn btn-secondary btn-sm" :disabled="loading || busy" @click="reveal(key)">
                {{ t('researchWorkspace.keyReveal') }}
              </button>
              <button v-if="key.status !== 'disabled'" type="button" class="btn btn-secondary btn-sm" :disabled="loading || busy" @click="openEditor(key)">
                {{ t('common.edit') }}
              </button>
              <button
                v-if="key.status !== 'disabled'"
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="loading || busy"
                @click="toggle(key)"
              >
                {{ t(key.status === 'active' ? 'keys.disable' : 'keys.enable') }}
              </button>
              <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || busy" @click="confirm(key, 'delete')">
                {{ t('common.delete') }}
              </button>
            </div>
          </div>

          <dl class="flex flex-wrap gap-x-5 gap-y-1 text-xs text-gray-500 dark:text-dark-400">
            <div v-if="key.quota || key.quota_used" class="flex items-center gap-1.5">
              <dt>{{ t('keys.quota') }}</dt>
              <dd class="tabular-nums">{{ money.format(key.quota_used) }}<template v-if="key.quota"> / {{ money.format(key.quota) }}</template></dd>
              <button
                v-if="key.status !== 'disabled' && key.quota_used > 0"
                type="button"
                class="text-primary-700 hover:underline dark:text-primary-300"
                :disabled="loading || busy"
                @click="confirm(key, 'quota')"
              >{{ t('keys.resetQuotaUsed') }}</button>
            </div>
            <div v-if="rateUsage(key).length" class="flex flex-wrap items-center gap-1.5">
              <dt>{{ t('keys.rateLimitColumn') }}</dt>
              <dd class="tabular-nums">{{ rateUsage(key).join(' · ') }}</dd>
              <button
                v-if="key.status !== 'disabled' && (key.usage_5h || key.usage_1d || key.usage_7d)"
                type="button"
                class="text-primary-700 hover:underline dark:text-primary-300"
                :disabled="loading || busy"
                @click="confirm(key, 'rateLimits')"
              >{{ t('keys.resetRateLimitUsage') }}</button>
            </div>
            <div v-if="key.expires_at" class="flex items-center gap-1.5">
              <dt>{{ t('keys.expiresAt') }}</dt>
              <dd class="tabular-nums">{{ formatDateTime(key.expires_at) }}</dd>
            </div>
          </dl>
        </li>
      </ul>
    </template>

    <ResearchMemberKeyForm
      v-if="editor && data"
      :api-key="editor.key"
      :groups="data.groups"
      :busy="busy"
      :error="editor.error"
      @close="editor = undefined"
      @create="create"
      @update="update"
    />

    <ConfirmDialog
      v-if="confirmation"
      :show="true"
      :title="confirmation.title"
      :message="confirmation.message"
      :danger="confirmation.action === 'delete'"
      :confirm-text="t(confirmation.action === 'delete' ? 'common.delete' : 'keys.reset')"
      @cancel="confirmation = undefined"
      @confirm="applyConfirmation"
    />

    <BaseDialog
      :show="Boolean(secret)"
      :title="t('researchWorkspace.keyReveal')"
      width="narrow"
      @close="secret = undefined"
    >
      <div v-if="secret" class="space-y-2">
        <label class="block">
          <span class="input-label break-all">{{ secret.name }}</span>
          <input :value="secret.key" class="input min-w-0 font-mono" readonly spellcheck="false" @focus="selectInput" />
        </label>
        <p v-if="secret.copyFailed" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ t('researchWorkspace.copyFailed') }}</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="secret = undefined">{{ t('common.close') }}</button>
          <button type="button" class="btn btn-primary" @click="copy">{{ t('researchWorkspace.copy') }}</button>
        </div>
      </div>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ResearchMemberKeyForm from './ResearchMemberKeyForm.vue'
import { researchMember as api, ResearchMemberError, type MemberApiKey, type MemberKeys } from '@/api/researchMember'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import type { ApiKey, CreateApiKeyRequest, UpdateApiKeyRequest } from '@/types'

type ManagedKey = Omit<MemberApiKey, 'key'>
type EditableKey = Omit<ApiKey, 'key'>
type Action = 'delete' | 'quota' | 'rateLimits'

const props = defineProps<{ session: string }>()
const emit = defineEmits<{ 'session-expired': [session: string] }>()
const { t } = useI18n()
const app = useAppStore()
const { copyToClipboard } = useClipboard()
const data = ref<Omit<MemberKeys, 'keys'> & { keys: ManagedKey[] }>()
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const editor = ref<{ key?: EditableKey; error: string }>()
const secret = ref<{ name: string; key: string; copyFailed: boolean }>()
const confirmation = ref<{ id: number; action: Action; title: string; message: string }>()
const groupNames = computed(() => new Map(data.value?.groups.map(group => [group.id, group.name])))
const money = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
let mounted = true

function statusLabel(status: ManagedKey['status']) {
  return status === 'disabled' ? t('researchWorkspace.revoked') : t('keys.status.' + status)
}

function rateUsage(key: ManagedKey) {
  const values = [
    { label: 'keys.rateLimit5h', limit: key.rate_limit_5h, used: key.usage_5h },
    { label: 'keys.rateLimit1d', limit: key.rate_limit_1d, used: key.usage_1d },
    { label: 'keys.rateLimit7d', limit: key.rate_limit_7d, used: key.usage_7d }
  ]
  return values.filter(({ limit, used }) => limit > 0 || used > 0)
    .map(({ label, limit, used }) => t(label) + ' ' + money.format(used) + (limit > 0 ? ' / ' + money.format(limit) : ''))
}

function messageFor(cause: unknown, fallback: string) {
  if (!(cause instanceof ResearchMemberError)) return t(fallback)
  if (cause.status === 401) {
    emit('session-expired', props.session)
    return ''
  }
  if (cause.reason === 'WORKSPACE_GROUP') return t('researchWorkspace.keyGroupUnavailable')
  if (cause.status === 400 || cause.status === 409) return cause.message || t(fallback)
  return t(fallback)
}

function metadata({ key: _secret, ...other }: MemberApiKey): ManagedKey {
  return other
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const result = await api.keys(props.session)
    if (mounted) data.value = { groups: result.groups, keys: result.keys.map(metadata) }
  } catch (cause) {
    if (mounted) error.value = messageFor(cause, 'researchWorkspace.keyLoadFailed')
  } finally {
    loading.value = false
  }
}

async function act(
  work: () => Promise<void>,
  fallback: string,
  editing = false
) {
  if (busy.value || loading.value) return
  busy.value = true
  error.value = ''
  if (editor.value) editor.value.error = ''
  try {
    await work()
  } catch (cause) {
    if (!mounted) return
    const message = messageFor(cause, fallback)
    if (editing && editor.value) {
      editor.value.error = message
      if (cause instanceof ResearchMemberError && cause.reason === 'WORKSPACE_GROUP') await load()
    } else {
      error.value = message
    }
  } finally {
    busy.value = false
  }
}

function openEditor(key?: ManagedKey) {
  if (key?.status === 'disabled') return
  editor.value = { key: key && { ...key, status: key.status }, error: '' }
}

function create(fields: CreateApiKeyRequest & { group_id: number }) {
  return act(async () => {
    const created = await api.createKey(props.session, fields)
    if (!mounted || !data.value) return
    data.value.keys.unshift(metadata(created))
    editor.value = undefined
    if (created.key) secret.value = { name: created.name, key: created.key, copyFailed: false }
    app.showSuccess(t('keys.keyCreatedSuccess'))
  }, 'researchWorkspace.keyIssueFailed', true)
}

function saveChanges(id: number, fields: UpdateApiKeyRequest, success: string, fallback: string, editing = false) {
  return act(async () => {
    const updated = await api.updateKey(props.session, id, fields)
    if (!mounted || !data.value) return
    const index = data.value.keys.findIndex(key => key.id === id)
    if (index !== -1) data.value.keys[index] = metadata(updated)
    if (editing) editor.value = undefined
    app.showSuccess(t(success))
  }, fallback, editing)
}

function update(fields: UpdateApiKeyRequest) {
  const id = editor.value?.key?.id
  if (id !== undefined) return saveChanges(id, fields, 'keys.keyUpdatedSuccess', 'keys.failedToSave', true)
}

function toggle(key: ManagedKey) {
  const enabled = key.status !== 'active'
  return saveChanges(key.id, { status: enabled ? 'active' : 'inactive' },
    enabled ? 'keys.keyEnabledSuccess' : 'keys.keyDisabledSuccess', 'keys.failedToUpdateStatus')
}

function confirm(key: ManagedKey, action: Action) {
  const params = { name: key.name, used: key.quota_used }
  const copy = {
    delete: ['keys.deleteKey', 'keys.deleteConfirmMessage'],
    quota: ['keys.resetQuotaTitle', 'keys.resetQuotaConfirmMessage'],
    rateLimits: ['keys.resetRateLimitTitle', 'keys.resetRateLimitConfirmMessage']
  } as const
  const [title, message] = copy[action]
  confirmation.value = { id: key.id, action, title: t(title), message: t(message, params) }
}

function applyConfirmation() {
  const pending = confirmation.value
  confirmation.value = undefined
  if (!pending) return
  const { id, action } = pending
  if (action === 'quota') return saveChanges(id, { reset_quota: true }, 'keys.quotaResetSuccess', 'keys.failedToResetQuota')
  if (action === 'rateLimits') {
    return saveChanges(id, { reset_rate_limit_usage: true }, 'keys.rateLimitResetSuccess', 'keys.failedToResetRateLimit')
  }
  return act(async () => {
    await api.deleteKey(props.session, id)
    if (!mounted || !data.value) return
    data.value.keys = data.value.keys.filter(key => key.id !== id)
    app.showSuccess(t('keys.keyDeletedSuccess'))
  }, 'keys.failedToDelete')
}

function reveal(key: ManagedKey) {
  return act(async () => {
    const revealed = await api.getKey(props.session, key.id)
    if (!mounted) return
    if (!revealed.key) {
      error.value = t('researchWorkspace.keyRevealFailed')
      return
    }
    secret.value = { name: revealed.name, key: revealed.key, copyFailed: false }
  }, 'researchWorkspace.keyRevealFailed')
}

async function copy() {
  const current = secret.value
  if (!current) return
  const copied = await copyToClipboard(current.key)
  if (secret.value === current) current.copyFailed = !copied
}

function selectInput(event: FocusEvent) {
  if (event.target instanceof HTMLInputElement) event.target.select()
}

onMounted(() => void load())
onBeforeUnmount(() => {
  mounted = false
  secret.value = undefined
})
</script>

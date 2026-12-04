<template>
  <BaseDialog :show="true" :title="t(apiKey ? 'keys.editKey' : 'keys.createKey')" @close="close">
    <form class="space-y-4" @submit.prevent="save">
      <fieldset :disabled="busy" class="space-y-4">
        <label class="block">
          <span class="input-label">{{ t('keys.nameLabel') }}</span>
          <input v-model.trim="name" class="input" maxlength="100" required />
        </label>
        <label class="block">
          <span class="input-label">{{ t('researchWorkspace.groups') }}</span>
          <select v-model.number="groupId" class="input" :required="!apiKey">
            <option value="" :disabled="!apiKey">
              {{ t(apiKey ? 'researchWorkspace.keyKeepGroup' : 'researchWorkspace.keyGroup') }}
            </option>
            <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
          </select>
        </label>

        <details :open="hasOptions" class="rounded-lg border border-gray-200 p-3 dark:border-dark-700">
          <summary class="cursor-pointer text-sm font-medium">{{ t('researchWorkspace.keyOptions') }}</summary>
          <div class="mt-4 space-y-4">
            <label v-if="!apiKey" class="block">
              <span class="input-label">{{ t('keys.customKeyLabel') }}</span>
              <input
                v-model.trim="customKey"
                class="input font-mono"
                minlength="16"
                pattern="[A-Za-z0-9_\-]+"
                autocomplete="off"
                spellcheck="false"
              />
              <span class="input-hint block">{{ t('keys.customKeyHint') }}</span>
            </label>

            <div class="grid gap-3 sm:grid-cols-2">
              <label class="block">
                <span class="input-label">{{ t('keys.ipWhitelist') }}</span>
                <textarea v-model="whitelist" class="input font-mono" rows="3" spellcheck="false" />
                <span class="input-hint block">{{ t('keys.ipWhitelistHint') }}</span>
              </label>
              <label class="block">
                <span class="input-label">{{ t('keys.ipBlacklist') }}</span>
                <textarea v-model="blacklist" class="input font-mono" rows="3" spellcheck="false" />
                <span class="input-hint block">{{ t('keys.ipBlacklistHint') }}</span>
              </label>
              <label class="block">
                <span class="input-label">{{ t('keys.quotaAmount') }}</span>
                <input v-model.number="quota" class="input" type="number" min="0" step="any" />
                <span class="input-hint block">{{ t('keys.quotaAmountHint') }}</span>
              </label>
              <label v-if="apiKey" class="block">
                <span class="input-label">{{ t('keys.expirationDate') }}</span>
                <input v-model="expiresAt" class="input" type="datetime-local" />
                <span class="input-hint block">{{ t('researchWorkspace.keyExpirationHint') }}</span>
              </label>
              <label v-else class="block">
                <span class="input-label">{{ t('researchWorkspace.keyExpirationDays') }}</span>
                <input v-model.number="expiresInDays" class="input" type="number" min="1" step="1" />
                <span class="input-hint block">{{ t('researchWorkspace.keyExpirationHint') }}</span>
              </label>
            </div>

            <fieldset>
              <legend class="text-sm font-medium">{{ t('keys.rateLimitSection') }}</legend>
              <p class="input-hint">{{ t('keys.rateLimitHint') }}</p>
              <div class="mt-2 grid gap-3 sm:grid-cols-3">
                <label v-for="window in rateWindows" :key="window.field" class="block">
                  <span class="input-label">{{ t(window.label) }}</span>
                  <input v-model.number="rateLimits[window.field]" class="input" type="number" min="0" step="any" />
                </label>
              </div>
            </fieldset>
          </div>
        </details>
      </fieldset>

      <p v-if="validationError || error" role="alert" class="text-sm text-red-600 dark:text-red-400">
        {{ validationError || error }}
      </p>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="busy">
          {{ t(apiKey ? 'common.save' : 'keys.createKey') }}
        </button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { formatDateTimeLocalInput, parseDateTimeLocalInput } from '@/utils/format'
import type { ResearchGroup } from '@/api/researchWorkspaces'
import type { ApiKey, CreateApiKeyRequest, UpdateApiKeyRequest } from '@/types'

const props = defineProps<{
  apiKey?: Omit<ApiKey, 'key'>
  groups: ResearchGroup[]
  busy: boolean
  error: string
}>()
const emit = defineEmits<{
  close: []
  create: [data: CreateApiKeyRequest & { group_id: number }]
  update: [data: UpdateApiKeyRequest]
}>()

const { t } = useI18n()
const apiKey = props.apiKey
const name = ref(apiKey?.name ?? '')
const groupId = ref<number | ''>(apiKey?.group_id && props.groups.some(group => group.id === apiKey.group_id)
  ? apiKey.group_id
  : '')
const customKey = ref('')
const whitelist = ref(apiKey?.ip_whitelist?.join('\n') ?? '')
const blacklist = ref(apiKey?.ip_blacklist?.join('\n') ?? '')
const quota = ref<number | ''>(apiKey?.quota || '')
const expiresInDays = ref<number | ''>('')
const initialExpiry = apiKey?.expires_at ? formatDateTimeLocalInput(Date.parse(apiKey.expires_at) / 1000) : ''
const expiresAt = ref(initialExpiry)
const rateWindows = [
  { field: 'rate_limit_5h', label: 'keys.rateLimit5h' },
  { field: 'rate_limit_1d', label: 'keys.rateLimit1d' },
  { field: 'rate_limit_7d', label: 'keys.rateLimit7d' }
] as const
const rateLimits = reactive<Record<typeof rateWindows[number]['field'], number | ''>>({
  rate_limit_5h: apiKey?.rate_limit_5h || '',
  rate_limit_1d: apiKey?.rate_limit_1d || '',
  rate_limit_7d: apiKey?.rate_limit_7d || ''
})
const hasOptions = Boolean(whitelist.value || blacklist.value || quota.value || initialExpiry
  || Object.values(rateLimits).some(Boolean))
const validationError = ref('')

watch(() => props.groups, groups => {
  if (groupId.value !== '' && !groups.some(group => group.id === groupId.value)) groupId.value = ''
})

function close() {
  if (!props.busy) emit('close')
}

function ipList(input: string) {
  return input.split('\n').map(ip => ip.trim()).filter(Boolean)
}

function save() {
  if (props.busy) return
  validationError.value = ''
  const fields = {
    ip_whitelist: ipList(whitelist.value),
    ip_blacklist: ipList(blacklist.value),
    quota: Number(quota.value),
    rate_limit_5h: Number(rateLimits.rate_limit_5h),
    rate_limit_1d: Number(rateLimits.rate_limit_1d),
    rate_limit_7d: Number(rateLimits.rate_limit_7d)
  }
  if (apiKey) {
    const changeExpiry = expiresAt.value !== initialExpiry
    const expiry = changeExpiry && expiresAt.value ? parseDateTimeLocalInput(expiresAt.value) : null
    if (changeExpiry && expiresAt.value && expiry === null) {
      validationError.value = t('researchWorkspace.keyExpirationInvalid')
      return
    }
    emit('update', {
      ...fields,
      ...(name.value !== apiKey.name ? { name: name.value } : {}),
      ...(groupId.value !== '' && groupId.value !== apiKey.group_id ? { group_id: groupId.value } : {}),
      ...(changeExpiry ? { expires_at: expiry === null ? '' : new Date(expiry * 1000).toISOString() } : {})
    })
  } else if (groupId.value !== '') {
    emit('create', {
      ...fields,
      name: name.value,
      group_id: groupId.value,
      ...(customKey.value ? { custom_key: customKey.value } : {}),
      ...(expiresInDays.value ? { expires_in_days: expiresInDays.value } : {})
    })
  }
}
</script>

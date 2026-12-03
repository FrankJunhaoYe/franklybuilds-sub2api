<template>
  <AuthLayout v-if="!profile || invite">
    <div v-if="loading" class="text-center text-sm text-gray-500 dark:text-dark-400" role="status">{{ t('common.loading') }}</div>
    <form v-else class="space-y-4" @submit.prevent="submit">
      <div class="text-center">
        <h2 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ tr(invite ? 'activateMember' : 'memberSignIn') }}</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-dark-400">{{ tr(invite ? 'activationHelp' : 'memberSignInHelp') }}</p>
      </div>
      <label v-if="!invite" class="block">
        <span class="input-label">{{ tr('loginCode') }}</span>
        <input v-model.trim="code" class="input font-mono" autocomplete="username" autocapitalize="characters" required maxlength="24" placeholder="RW-100" :disabled="busy" />
      </label>
      <label class="block">
        <span class="input-label">{{ t('auth.passwordLabel') }}</span>
        <input v-model="password" class="input" type="password" :autocomplete="invite ? 'new-password' : 'current-password'" required maxlength="72" :disabled="busy" />
      </label>
      <template v-if="invite">
        <label class="block">
          <span class="input-label">{{ tr('confirmMemberPassword') }}</span>
          <input v-model="confirmPassword" class="input" type="password" autocomplete="new-password" required maxlength="72" :disabled="busy" />
        </label>
        <p class="text-xs text-gray-500 dark:text-dark-400">{{ tr('memberPasswordLength') }}</p>
      </template>
      <LoginAgreementPrompt
        v-if="agreementDocuments.length"
        :accepted="agreementAccepted"
        :documents="agreementDocuments"
        :mode="agreementMode"
        :updated-at="agreementUpdatedAt"
        :visible="agreementVisible"
        @accept="acceptAgreement"
        @reject="rejectAgreement"
        @open="agreementVisible = true"
      />
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <button type="submit" class="btn btn-primary w-full" :disabled="busy || !app.publicSettingsLoaded || (agreementDocuments.length > 0 && !agreementAccepted)">
        {{ tr(invite ? 'activateAndSignIn' : 'signInMember') }}
      </button>
      <button v-if="invite" type="button" class="block w-full text-center text-sm font-medium text-primary-700 hover:underline dark:text-primary-300" :disabled="busy" @click="leaveInvite">
        {{ tr('backToMemberSignIn') }}
      </button>
    </form>
    <template #footer>
      <RouterLink v-if="!invite" to="/login" class="font-medium text-primary-600 hover:underline dark:text-primary-400">{{ tr('siteSignIn') }}</RouterLink>
    </template>
  </AuthLayout>

  <main v-else class="min-h-screen bg-gray-50 text-gray-900 dark:bg-dark-950 dark:text-white">
    <header class="border-b border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900">
      <div class="mx-auto flex max-w-6xl items-center justify-between gap-4 px-4 py-3 sm:px-6">
        <div class="flex min-w-0 items-center gap-2.5">
          <img :src="siteLogo || '/logo.svg'" alt="" class="h-8 w-8 shrink-0 rounded-md object-contain" />
          <span class="truncate font-semibold">{{ app.siteName }}</span>
        </div>
        <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="busy" @click="signOut">{{ tr('signOutMember') }}</button>
      </div>
    </header>

    <div class="mx-auto max-w-6xl space-y-5 px-4 py-6 sm:px-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="break-words text-2xl font-semibold">{{ profile.workspace_name }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ profile.member.name }} <span aria-hidden="true">·</span> {{ tr('loginCode') }} <strong class="font-mono">{{ profile.login_code }}</strong></p>
        </div>
        <button type="button" class="btn btn-secondary" :disabled="busy || usageLoading" @click="refresh">{{ tr('refreshUsage') }}</button>
      </div>

      <section class="grid gap-3 sm:grid-cols-3" :aria-label="tr('personalUsage')">
        <div class="card p-4">
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('available') }}</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">{{ money.format(profile.member.available) }}</p>
        </div>
        <div class="card p-4">
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('weekUsed') }}</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">{{ money.format(profile.member.week_used) }}</p>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ tokenLabel(profile.member.week_tokens, profile.member.week_missing_token_requests) }}</p>
        </div>
        <div class="card p-4">
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('monthUsed') }}</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">{{ money.format(profile.member.month_used) }}</p>
          <p class="mt-1 flex flex-wrap gap-x-2 text-xs text-gray-500 dark:text-dark-400">
            <span>{{ tokenLabel(profile.member.month_tokens, profile.member.month_missing_token_requests) }}</span>
            <span>{{ t('researchWorkspace.requests', { count: count.format(profile.member.month_requests) }) }}</span>
          </p>
        </div>
      </section>

      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <section class="card space-y-3 p-4" :aria-label="tr('keys')">
        <h2 class="font-semibold">{{ tr('keys') }}</h2>
        <div v-if="!keyData && busy" class="text-sm" role="status">{{ t('common.loading') }}</div>
        <template v-if="keyData">
          <p v-if="!keyData.keys.length" class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noKeys') }}</p>
          <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
            <li v-for="key in keyData.keys" :key="key.id" class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
              <span class="break-all">{{ key.name }} <small class="text-gray-500 dark:text-dark-400">{{ groupNames.get(key.group_id) }}</small></span>
              <span v-if="key.status !== 'active'">{{ tr('revoked') }}</span>
            </li>
          </ul>
          <form v-if="keyData.groups.length" class="flex flex-wrap items-end gap-3" @submit.prevent="issueKey">
            <label class="min-w-0 flex-1 basis-48">
              <span class="input-label">{{ tr('keyName') }}</span>
              <input v-model.trim="keyName" class="input" maxlength="100" required :disabled="busy" />
            </label>
            <label class="min-w-0 flex-1 basis-48">
              <span class="input-label">{{ tr('groups') }}</span>
              <select v-model.number="keyGroup" class="input" required :disabled="busy">
                <option disabled value="">{{ tr('keyGroup') }}</option>
                <option v-for="group in keyData.groups" :key="group.id" :value="group.id">{{ group.name }}</option>
              </select>
            </label>
            <button type="submit" class="btn btn-primary" :disabled="busy">{{ tr('issueKey') }}</button>
          </form>
          <p v-else class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noGroups') }}</p>
        </template>
        <div v-if="issuedKey" class="rounded-lg bg-primary-50 p-3 dark:bg-primary-900/20">
          <p class="mb-2 text-sm">{{ tr('keyCreated') }}</p>
          <div class="flex items-center gap-2">
            <input class="input min-w-0 font-mono" :value="issuedKey" readonly :aria-label="tr('keys')" />
            <button type="button" class="btn btn-secondary shrink-0" @click="copyKey">{{ tr('copy') }}</button>
          </div>
        </div>
        <p v-if="keyError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ keyError }}</p>
      </section>
      <section class="card overflow-hidden" :aria-label="tr('usage')">
        <div class="flex flex-wrap items-baseline gap-x-2 px-4 py-3">
          <h2 class="font-semibold">{{ tr('usage') }}</h2>
          <span class="text-xs text-gray-500 dark:text-dark-400">{{ tr('usageTimezone') }}</span>
        </div>
        <div v-if="usageLoading && !rows.length" class="px-4 pb-5 text-sm" role="status">{{ t('common.loading') }}</div>
        <p v-else-if="!rows.length && !error" class="px-4 pb-5 text-sm text-gray-500 dark:text-dark-400">{{ tr('noUsage') }}</p>
        <ResearchUsageTable v-else-if="rows.length" :rows="rows" />
        <button v-if="hasMore" type="button" class="btn btn-secondary btn-sm m-4" :disabled="usageLoading" @click="loadUsage(true)">{{ tr('more') }}</button>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AuthLayout from '@/components/layout/AuthLayout.vue'
import LoginAgreementPrompt from '@/components/auth/LoginAgreementPrompt.vue'
import ResearchUsageTable from '@/components/user/ResearchUsageTable.vue'
import { useAppStore } from '@/stores/app'
import { sanitizeUrl } from '@/utils/url'
import { getResearchMemberToken, researchMember as api, ResearchMemberError, setResearchMemberToken, type MemberProfile } from '@/api/researchMember'
import type { ResearchCharge } from '@/api/researchWorkspaces'

const { t } = useI18n()
const tr = (key: string) => t('researchWorkspace.' + key)
const app = useAppStore()
const route = useRoute()
const router = useRouter()

const code = ref('')
const password = ref('')
const confirmPassword = ref('')
const invite = ref('')
const busy = ref(false)
const error = ref('')
const token = ref(getResearchMemberToken())
const loading = ref(Boolean(token.value))
const profile = ref<MemberProfile>()
const rows = ref<ResearchCharge[]>([])
const hasMore = ref(false)
const usageLoading = ref(false)
const keyData = ref<Awaited<ReturnType<typeof api.keys>>>()
const keyName = ref('')
const keyGroup = ref<number | ''>('')
const issuedKey = ref('')
const keyError = ref('')
const groupNames = computed(() => new Map(keyData.value?.groups.map(group => [group.id, group.name])))
const agreementAccepted = ref(false)
const agreementVisible = ref(false)

const settings = computed(() => app.cachedPublicSettings)
const agreementDocuments = computed(() => settings.value?.login_agreement_enabled
  ? settings.value.login_agreement_documents?.filter(doc => doc.title?.trim()) ?? []
  : [])
const agreementMode = computed(() => settings.value?.login_agreement_mode === 'checkbox' ? 'checkbox' : 'modal')
const agreementUpdatedAt = computed(() => settings.value?.login_agreement_updated_at || '')
const siteLogo = computed(() => sanitizeUrl(app.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const money = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
const count = new Intl.NumberFormat()
const tokenLabel = (total: number, missing: number) => missing && !total
  ? tr('missingTokens')
  : t(missing ? 'researchWorkspace.partialTokens' : 'researchWorkspace.tokenCount', { count: count.format(total) })

function acceptAgreement() {
  agreementAccepted.value = true
  agreementVisible.value = false
}

function rejectAgreement() {
  agreementAccepted.value = false
  agreementVisible.value = false
}

function forgetSession() {
  token.value = ''
  profile.value = undefined
  rows.value = []
  hasMore.value = false
  keyData.value = undefined
  keyName.value = ''
  keyGroup.value = ''
  issuedKey.value = ''
  keyError.value = ''
  setResearchMemberToken('')
}

function leaveInvite() {
  invite.value = ''
  password.value = ''
  confirmPassword.value = ''
  error.value = ''
}

function showRequestError(cause: unknown, mode?: 'activate' | 'login') {
  if (cause instanceof ResearchMemberError) {
    if (cause.status === 429) {
      error.value = tr('memberRateLimit')
      return
    }
    if (cause.reason === 'WORKSPACE_MEMBER_PASSWORD_INVALID') {
      error.value = tr('memberPasswordLength')
      return
    }
    if (!mode && (cause.status === 401 || cause.status === 403)) {
      forgetSession()
      error.value = tr('memberSessionExpired')
      return
    }
    if (mode && (cause.status === 400 || cause.status === 401 || cause.status === 403 || cause.status === 404 || cause.status === 410)) {
      error.value = tr(mode === 'activate' ? 'inviteInvalid' : 'credentialsInvalid')
      return
    }
  }
  error.value = tr('error')
}

async function loadUsage(append = false) {
  const sessionToken = token.value
  usageLoading.value = true
  try {
    const result = await api.usage(sessionToken, append ? rows.value.at(-1)?.id : undefined)
    if (token.value !== sessionToken) return
    rows.value = append ? [...rows.value, ...result] : result
    hasMore.value = result.length === 50
  } catch (cause) {
    if (token.value === sessionToken) showRequestError(cause)
  } finally {
    usageLoading.value = false
  }
}

async function loadKeys(session: string) {
  try {
    const result = await api.keys(session)
    if (token.value !== session) return
    keyData.value = result
    if (!result.groups.some(group => group.id === keyGroup.value)) keyGroup.value = ''
  } catch (cause) {
    if (token.value !== session) return
    if (cause instanceof ResearchMemberError && (cause.status === 401 || cause.status === 403)) {
      showRequestError(cause)
    } else {
      keyError.value = tr('keyLoadFailed')
    }
  }
}

async function issueKey() {
  if (busy.value || !keyData.value || !keyGroup.value || !keyName.value) return
  const session = token.value
  busy.value = true
  keyError.value = ''
  try {
    const { key, ...metadata } = await api.issueKey(session, keyName.value, keyGroup.value)
    if (token.value !== session || !keyData.value) return
    issuedKey.value = key ?? ''
    keyData.value.keys.unshift(metadata)
    keyName.value = ''
  } catch (cause) {
    if (token.value !== session) return
    if (cause instanceof ResearchMemberError && cause.reason === 'WORKSPACE_GROUP') {
      await loadKeys(session)
      if (token.value === session) keyError.value = tr('keyGroupUnavailable')
    } else if (cause instanceof ResearchMemberError && (cause.status === 401 || cause.status === 403)) {
      showRequestError(cause)
    } else {
      keyError.value = tr('keyIssueFailed')
    }
  } finally {
    busy.value = false
  }
}

async function copyKey() {
  try {
    await navigator.clipboard.writeText(issuedKey.value)
    app.showSuccess(tr('copied'))
  } catch {
    keyError.value = tr('copyFailed')
  }
}

async function refresh() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  keyError.value = ''
  try {
    profile.value = await api.profile(token.value)
    code.value = profile.value.login_code
    await Promise.all([loadUsage(), loadKeys(token.value)])
  } catch (cause) {
    showRequestError(cause)
  } finally {
    busy.value = false
    loading.value = false
  }
}

async function submit() {
  if (busy.value || !app.publicSettingsLoaded || (agreementDocuments.value.length > 0 && !agreementAccepted.value)) return
  const mode = invite.value ? 'activate' : 'login'
  if (mode === 'activate') {
    if ([...password.value].length < 8 || new TextEncoder().encode(password.value).length > 72) {
      error.value = tr('memberPasswordLength')
      return
    }
    if (password.value !== confirmPassword.value) {
      error.value = tr('memberPasswordMismatch')
      return
    }
  }
  busy.value = true
  error.value = ''
  try {
    const session = mode === 'activate'
      ? await api.activate(invite.value, password.value)
      : await api.login(code.value, password.value)
    forgetSession()
    loading.value = true
    leaveInvite()
    token.value = session.access_token
    code.value = session.login_code
    setResearchMemberToken(session.access_token)
  } catch (cause) {
    showRequestError(cause, mode)
  } finally {
    busy.value = false
  }
  if (token.value && !error.value) await refresh()
}

async function signOut() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.logout(token.value)
    forgetSession()
  } catch (cause) {
    showRequestError(cause)
  } finally {
    busy.value = false
  }
}

watch(() => route.hash, (hash) => {
  const pending = new URLSearchParams(hash.slice(1)).get('invite')
  if (!pending) return
  invite.value = pending
  password.value = ''
  confirmPassword.value = ''
  error.value = ''
  void router.replace({ name: 'ResearchMember' })
}, { immediate: true })

watch(() => settings.value?.login_agreement_revision, () => {
  agreementAccepted.value = false
})

onMounted(() => {
  void app.fetchPublicSettings().then(() => {
    if (!app.publicSettingsLoaded && !error.value) error.value = tr('loadFailed')
  })
  if (token.value) void refresh()
})
</script>

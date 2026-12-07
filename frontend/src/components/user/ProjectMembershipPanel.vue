<template>
  <p v-if="error" class="card p-4 text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>

  <section v-if="linkedInvite || home?.invites.length" class="card space-y-3 p-4">
    <h2 class="font-semibold">{{ tr('invitations') }}</h2>
    <div v-if="linkedInvite" class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <p class="text-sm font-medium">{{ linkedInvite.workspace_name }}</p>
        <p v-if="!canAccept" class="mt-1 text-xs text-gray-500 dark:text-dark-400">
          {{ t('researchWorkspace.invitationWrongAccount', { email: linkedInvite.email }) }}
        </p>
      </div>
      <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !canAccept" @click="accept">
        {{ tr('acceptInvitation') }}
      </button>
    </div>
    <ul v-if="otherInvites.length" class="divide-y divide-gray-100 dark:divide-dark-700">
      <li v-for="invite in otherInvites" :key="invite.id" class="flex flex-wrap items-center justify-between gap-3 py-2">
        <div>
          <p class="text-sm font-medium">{{ invite.workspace_name }}</p>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ tr('openInvitationEmail') }}</p>
        </div>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="resend(invite.id)">
          {{ tr('resendInvitation') }}
        </button>
      </li>
    </ul>
  </section>

  <section v-if="home?.workspace" class="card space-y-4 p-4">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h2 class="font-semibold">{{ tr('myProject') }} · {{ home.workspace.name }}</h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
          {{ tr(home.workspace.active ? 'projectAvailableForMember' : 'inactive') }}
          <strong v-if="home.workspace.active" class="tabular-nums">{{ money.format(home.workspace.available) }}</strong>
        </p>
        <p v-if="home.workspace.active && home.workspace.available < home.workspace.entitlement" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
          {{ t('researchWorkspace.projectWalletLimited', { amount: money.format(home.workspace.entitlement) }) }}
        </p>
      </div>
      <div class="flex flex-wrap gap-2">
        <RouterLink v-if="home.workspace.active" :to="{ name: 'Keys', query: { create: 'project' } }" class="btn btn-primary btn-sm">
          {{ tr('issueKey') }}
        </RouterLink>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="showLeave = true">
          {{ tr('leaveProject') }}
        </button>
      </div>
    </div>
    <details v-if="home.workspace.active" @toggle="loadUsage">
      <summary class="cursor-pointer text-sm font-medium">{{ tr('usage') }}</summary>
      <p v-if="usageLoading" class="mt-3 text-sm" role="status">{{ t('common.loading') }}</p>
      <p v-else-if="!usage.length" class="mt-3 text-sm text-gray-500 dark:text-dark-400">{{ tr('noUsage') }}</p>
      <ResearchUsageTable v-else class="mt-3" :rows="usage" />
      <button v-if="usageHasMore" type="button" class="btn btn-secondary btn-sm mt-3" :disabled="usageLoading" @click="fetchUsage(true)">
        {{ tr('more') }}
      </button>
    </details>
  </section>

  <BaseDialog :show="showLeave" :title="tr('leaveProject')" width="narrow" @close="showLeave = false">
    <p class="text-sm">{{ t('researchWorkspace.leaveProjectConfirm', { name: home?.workspace?.name }) }}</p>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="showLeave = false">{{ t('common.cancel') }}</button>
      <button type="button" class="btn btn-danger" :disabled="busy" @click="leave">{{ tr('leaveProject') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ResearchUsageTable from '@/components/user/ResearchUsageTable.vue'
import { projectInvitation, researchWorkspaces as api, type ProjectInvitationDetails, type ProjectMemberHome, type ResearchCharge } from '@/api/researchWorkspaces'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { projectInvitationToken } from '@/utils/projectInvitationRoute'

const emit = defineEmits<{ content: [show: boolean] }>()
const { t } = useI18n()
const tr = (key: string) => t('researchWorkspace.' + key)
const route = useRoute()
const router = useRouter()
const app = useAppStore()
const auth = useAuthStore()
const home = ref<ProjectMemberHome>()
const linkedInvite = ref<ProjectInvitationDetails>()
const busy = ref(false)
const showLeave = ref(false)
const error = ref('')
const usage = ref<ResearchCharge[]>([])
const usageHasMore = ref(false)
const usageLoading = ref(false)
let usageLoaded = false
const money = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })

const linkedToken = computed(() => projectInvitationToken(route))
const otherInvites = computed(() => (home.value?.invites ?? []).filter((invite) => invite.id !== linkedInvite.value?.id))
const canAccept = computed(() => linkedInvite.value &&
  linkedInvite.value.email.toLowerCase() === auth.user?.email?.trim().toLowerCase())

watch([home, linkedInvite], () => emit('content', !!(home.value?.workspace || home.value?.invites.length || linkedInvite.value)))
watch(linkedToken, async (token) => {
  linkedInvite.value = undefined
  if (!token) return
  try {
    const invitation = await projectInvitation(token)
    if (token === linkedToken.value) linkedInvite.value = invitation
  } catch {
    if (token === linkedToken.value) error.value = tr('inviteInvalid')
  }
}, { immediate: true })

onMounted(async () => {
  try {
    await refresh()
  } catch {
    error.value = tr('loadFailed')
  }
})

async function refresh() {
  home.value = await api.me()
}

async function execute(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch (err) {
    error.value = (err as { message?: string }).message || tr('error')
  } finally {
    busy.value = false
  }
}

function accept() {
  const invite = linkedInvite.value
  if (!invite || !canAccept.value) return
  return execute(async () => {
    await api.acceptInvitation(invite.id, linkedToken.value)
    const query = { ...route.query }
    delete query.project_invite
    await router.replace({ query, hash: '' })
    await refresh()
    app.showSuccess(tr('invitationAccepted'))
  })
}

function resend(id: number) {
  return execute(async () => {
    await api.resendInvitation(id)
    app.showSuccess(tr('invitationSent'))
  })
}

function leave() {
  return execute(async () => {
    await api.leave()
    showLeave.value = false
    usage.value = []
    usageLoaded = false
    usageHasMore.value = false
    await refresh()
    app.showSuccess(tr('leftProject'))
  })
}

function loadUsage(event: Event) {
  if (!usageLoaded && (event.currentTarget as HTMLDetailsElement).open) void fetchUsage()
}

async function fetchUsage(append = false) {
  const workspace = home.value?.workspace?.id
  if (!workspace || usageLoading.value) return
  usageLoading.value = true
  try {
    const rows = await api.myUsage(append ? { before: usage.value.at(-1)?.id } : {})
    if (home.value?.workspace?.id !== workspace) return
    usage.value = append ? [...usage.value, ...rows] : rows
    usageHasMore.value = rows.length >= 50
    usageLoaded = true
  } catch {
    error.value = tr('loadFailed')
  } finally {
    usageLoading.value = false
  }
}
</script>

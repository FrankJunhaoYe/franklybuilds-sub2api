<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ selectedWorkspace?.name || tr('title') }}</h1>
          <p v-if="selectedAdminWorkspace" class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ tr('owner') }} {{ selectedAdminWorkspace.owner_email }}
          </p>
          <p v-if="overview" class="mt-1 flex flex-wrap gap-x-2 text-sm text-gray-500 dark:text-dark-400">
            <span>{{ overview.month }}</span><span aria-hidden="true">·</span><span>{{ tr('conversion') }}</span>
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <select v-if="workspaces.length > 1" v-model.number="workspaceID" class="input !w-auto max-w-full" :aria-label="tr('choose')" :disabled="loading || busy" @change="changeWorkspace">
            <option v-for="workspace in workspaces" :key="workspace.id" :value="workspace.id">{{ workspaceLabel(workspace) }}</option>
          </select>
          <button v-if="authStore.isAdmin" type="button" class="btn btn-secondary" :disabled="loading || busy" @click="openCreate">{{ tr('create') }}</button>
          <button v-if="selectedAdminWorkspace && overview" type="button" class="btn btn-secondary" :disabled="loading || busy" @click="openRates">{{ tr('projectRates') }}</button>
          <button v-if="selectedAdminWorkspace" type="button" class="btn btn-danger" :disabled="loading || busy" @click="openDelete(selectedAdminWorkspace)">{{ tr('deleteWorkspace') }}</button>
          <button v-if="overview" type="button" class="btn btn-secondary" :disabled="refreshingUsage" @click="refreshUsage">{{ tr('refreshUsage') }}</button>
          <button v-if="overview && canManage" type="button" class="btn btn-primary" :disabled="!activeMembers.length" @click="openGrant()">{{ tr('grant') }}</button>
        </div>
      </div>

      <div v-if="loading" class="card p-6 text-sm" role="status">{{ t('common.loading') }}</div>
      <div v-else-if="loadError" class="card p-6 text-sm text-red-600 dark:text-red-400" role="alert">{{ loadError }}</div>
      <div v-else-if="!selectedWorkspace && !memberContent" class="card p-6 text-sm text-gray-500 dark:text-dark-400">{{ tr(authStore.isAdmin ? 'noAdminWorkspaces' : 'noWorkspace') }}</div>

      <ProjectMembershipPanel @content="memberContent = $event" />

      <template v-if="overview">
        <section class="grid gap-3 md:grid-cols-3" :aria-label="tr('title')">
          <div class="card p-4">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('ownerBalance') }}</p>
            <p class="mt-1 text-2xl font-semibold tabular-nums">{{ money(overview.owner_balance) }}</p>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ tr('ownerBalanceHint') }}</p>
          </div>
          <div class="card p-4">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('used') }}</p>
            <p class="mt-1 text-2xl font-semibold tabular-nums">{{ spendMoney(overview.used) }}</p>
          </div>
          <div class="card p-4">
            <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('monthTokens') }}</p>
            <p class="mt-1 text-2xl font-semibold tabular-nums">
              {{ overview.month_requests > 0 && overview.month_missing_token_requests === overview.month_requests ? '—' : formatCount(overview.month_tokens) }}
            </p>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ countLabel('requests', overview.month_requests) }}</p>
            <p v-if="overview.month_missing_token_requests" class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
              {{ countLabel('partialUsage', overview.month_missing_token_requests) }}
            </p>
          </div>
        </section>

        <div class="card overflow-hidden">
          <nav class="flex flex-wrap gap-3 border-b border-gray-100 px-4 py-2 dark:border-dark-700" :aria-label="tr('title')">
            <button v-for="item in sections" :key="item" type="button" class="btn btn-sm"
              :class="section === item ? 'btn-primary' : 'btn-secondary'" :aria-pressed="section === item" @click="selectSection(item)">
              {{ tr(item) }}
            </button>
          </nav>

          <section v-if="section === 'members'" :aria-label="tr('members')">
            <div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
              <h2 class="text-base font-semibold">{{ tr('members') }} <span class="ml-1 text-sm font-normal text-gray-500 dark:text-dark-400">{{ overview.members.length }}</span></h2>
              <div class="flex flex-wrap items-center gap-2">
                <select v-if="overview.members.length > 1" v-model="memberOrder" class="input !w-auto !py-1.5 text-sm" :aria-label="tr('memberOrder')">
                  <option value="cost">{{ tr('costOrder') }}</option>
                  <option value="tokens">{{ tr('tokenOrder') }}</option>
                </select>
                <button v-if="canManage" type="button" class="btn btn-secondary btn-sm" @click="openInvitations">{{ tr('inviteMember') }}</button>
              </div>
            </div>
            <div v-if="!overview.members.length" class="px-4 pb-5 text-sm text-gray-500 dark:text-dark-400">{{ tr('noMembers') }}</div>
            <div v-else class="overflow-x-auto">
              <table class="workspace-table member-table">
                <thead><tr><th>{{ tr('member') }}</th><th>{{ tr('weekUsed') }}</th><th>{{ tr('monthUsed') }}</th><th>{{ tr('available') }}</th><th>{{ tr('actions') }}</th></tr></thead>
                <tbody>
                  <tr v-for="member in sortedMembers" :key="member.id">
                    <td>
                      <div class="flex items-center gap-2">
                        <span class="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300" aria-hidden="true">{{ Array.from(member.name)[0] }}</span>
                        <span class="min-w-0 break-words font-medium">{{ member.name }}<small v-if="!member.active" class="block text-gray-500 dark:text-dark-400">{{ tr('inactive') }}</small></span>
                      </div>
                    </td>
                    <td class="tabular-nums">
                      <span class="block text-xs text-gray-500 dark:text-dark-400 sm:hidden" aria-hidden="true">{{ tr('weekUsed') }}</span>
                      <span class="font-medium">{{ spendMoney(member.week_used) }}</span>
                      <span class="mt-0.5 block text-xs text-gray-500 dark:text-dark-400">{{ tokenLabel(member.week_tokens, member.week_missing_token_requests) }}</span>
                    </td>
                    <td class="tabular-nums">
                      <span class="block text-xs text-gray-500 dark:text-dark-400 sm:hidden" aria-hidden="true">{{ tr('monthUsed') }}</span>
                      <span class="font-medium">{{ spendMoney(member.month_used) }}</span>
                      <span class="mt-0.5 flex flex-wrap gap-x-2 text-xs text-gray-500 dark:text-dark-400">
                        <span>{{ tokenLabel(member.month_tokens, member.month_missing_token_requests) }}</span>
                        <span>{{ countLabel('requests', member.month_requests) }}</span>
                      </span>
                    </td>
                    <td class="font-semibold tabular-nums">
                      <span class="block text-xs font-normal text-gray-500 dark:text-dark-400 sm:hidden" aria-hidden="true">{{ tr('available') }}</span>
                      {{ money(member.available) }}
                    </td>
                    <td><div class="flex flex-wrap items-center gap-3">
                      <button v-if="canManage && member.active" type="button" class="workspace-link" @click="openGrant(member)">{{ tr('grant') }}</button>
                      <button v-if="canManage" type="button" class="workspace-link" @click="openManage(member)">{{ tr('manage') }}</button>
                      <button type="button" class="workspace-link" @click="showMemberUsage(member)">{{ tr('detail') }}</button>
                      <button v-if="selectedAdminWorkspace && !canManage" type="button" class="workspace-link !text-red-600 dark:!text-red-400" :disabled="busy" @click="confirmDeleteMember(member)">{{ tr('deleteMember') }}</button>
                    </div></td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>

          <section v-else-if="section === 'usage'" :aria-label="tr('usage')">
            <form class="flex flex-wrap items-end gap-2 px-4 py-3" @submit.prevent="loadUsage()">
              <h2 class="mr-auto self-center font-semibold">{{ tr('usage') }} <span class="ml-1 text-xs font-normal text-gray-500 dark:text-dark-400">{{ tr('usageTimezone') }}</span></h2>
              <select v-model.number="usageMember" class="input !w-auto" :aria-label="tr('member')">
                <option :value="0">{{ tr('allMembers') }}</option>
                <option v-for="member in overview.members" :key="member.id" :value="member.id">{{ member.name }}</option>
              </select>
              <input v-model.trim="usageModel" class="input !w-40" maxlength="150" :placeholder="tr('filterModel')" :aria-label="tr('filterModel')" />
              <button type="submit" class="btn btn-secondary" :disabled="usageLoading">{{ tr('filter') }}</button>
            </form>
            <p v-if="usageLoading && !usage.length" class="px-4 pb-4 text-sm" role="status">{{ t('common.loading') }}</p>
            <p v-else-if="!usage.length" class="px-4 pb-5 text-sm text-gray-500 dark:text-dark-400">{{ tr('noUsage') }}</p>
            <ResearchUsageTable v-else :rows="usage" show-member />
            <button v-if="hasMoreUsage" type="button" class="btn btn-secondary btn-sm m-4" :disabled="usageLoading" @click="loadUsage(true)">{{ tr('more') }}</button>
          </section>

          <section v-else :aria-label="tr('grants')">
            <div class="px-4 py-3"><h2 class="font-semibold">{{ tr('grants') }}</h2></div>
            <p v-if="!overview.grants.length" class="px-4 pb-5 text-sm text-gray-500 dark:text-dark-400">{{ tr('noGrants') }}</p>
            <div v-else class="overflow-x-auto">
              <table class="workspace-table allocation-table">
                <thead><tr><th>{{ tr('date') }}</th><th>{{ tr('member') }}</th><th>{{ tr('schedule') }}</th><th>{{ tr('amount') }}</th><th>{{ tr('available') }}</th><th v-if="canManage">{{ tr('actions') }}</th></tr></thead>
                <tbody><tr v-for="row in overview.grants" :key="row.id">
                  <td>{{ row.period_start }}</td><td>{{ row.member }}</td>
                  <td>{{ tr(row.schedule) }}<small v-if="row.note" class="block text-gray-500 dark:text-dark-400">{{ row.note }}</small><small v-if="row.cancelled" class="block text-gray-500 dark:text-dark-400">{{ tr('ruleStopped') }}</small></td>
                  <td class="tabular-nums"><small class="block text-gray-500 dark:text-dark-400 sm:hidden">{{ tr('amount') }}</small>{{ money(row.amount) }}</td>
                  <td class="tabular-nums"><small class="block text-gray-500 dark:text-dark-400 sm:hidden">{{ tr('available') }}</small>{{ !row.issued && row.available > 0 ? tr('scheduled') : spendMoney(row.available) }}</td>
                  <td v-if="canManage"><div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <button v-if="row.available > 0" type="button" class="workspace-link" :disabled="busy" @click="confirmReclaim(row)">{{ tr('reclaim') }}</button>
                    <button v-if="row.schedule !== 'once' && !row.cancelled" type="button" class="workspace-link" :disabled="busy" @click="confirmCancel(row)">{{ tr('cancelRule') }}</button>
                    <button v-else-if="row.available === 0" type="button" class="workspace-link !text-red-600 dark:!text-red-400" :disabled="busy" @click="confirmDeleteAllocation(row)">{{ tr('deleteAllocation') }}</button>
                  </div></td>
                </tr></tbody>
              </table>
            </div>
          </section>
        </div>
      </template>
    </div>

    <BaseDialog :show="dialog === 'delete'" :title="tr('deleteWorkspace')" width="narrow" @close="closeDialog">
      <p class="text-sm text-gray-600 dark:text-dark-300">
        {{ t('researchWorkspace.deleteConfirm', { name: pendingDelete?.name, owner: pendingDelete?.owner_email }) }}
      </p>
      <p v-if="dialogError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDialog">{{ t('common.cancel') }}</button>
          <button type="button" class="btn btn-danger" :disabled="busy || !pendingDelete" @click="deleteWorkspace">{{ t('common.delete') }}</button>
        </div>
      </template>
    </BaseDialog>

    <BaseDialog :show="dialog === 'deleteAllocation'" :title="tr('deleteAllocation')" width="narrow" @close="closeDialog">
      <p v-if="pendingAllocation" class="text-sm text-gray-600 dark:text-dark-300">
        {{ t('researchWorkspace.deleteAllocationConfirm', { member: pendingAllocation.member, date: pendingAllocation.period_start, amount: money(pendingAllocation.amount) }) }}
      </p>
      <p v-if="dialogError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDialog">{{ t('common.cancel') }}</button>
          <button type="button" class="btn btn-danger" :disabled="busy || !pendingAllocation" @click="deleteAllocation">{{ t('common.delete') }}</button>
        </div>
      </template>
    </BaseDialog>

    <BaseDialog :show="dialog === 'deleteMember'" :title="tr('deleteMember')" width="narrow" @close="closeDialog">
      <p class="text-sm text-gray-600 dark:text-dark-300">
        {{ t('researchWorkspace.' + (selectedMember?.legacy_managed === false ? 'removeOrdinaryMemberConfirm' : 'deleteMemberConfirm'), { name: selectedMember?.name }) }}
      </p>
      <p v-if="dialogError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDialog">{{ t('common.cancel') }}</button>
          <button type="button" class="btn btn-danger" :disabled="busy || !selectedMember" @click="deleteMember">{{ t('common.delete') }}</button>
        </div>
      </template>
    </BaseDialog>

    <BaseDialog :show="dialog === 'create'" :title="tr('setup')" @close="closeDialog">
      <form class="space-y-4" @submit.prevent="createWorkspace">
        <label class="block space-y-1"><span>{{ tr('workspaceName') }}</span><input v-model.trim="createForm.name" class="input" required maxlength="80" /></label>
        <label class="block space-y-1"><span>{{ tr('owner') }}</span><input v-model.trim="createForm.owner_email" type="email" class="input" required /></label>
        <fieldset class="space-y-2"><legend class="mb-2 font-medium">{{ tr('groups') }}</legend>
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('defaultGroups') }}</p>
          <p v-if="!platformGroups.length" class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noGroups') }}</p>
          <label v-for="group in platformGroups" :key="group.id" class="flex items-center gap-2 text-sm">
            <input v-model="createForm.group_ids" type="checkbox" :value="group.id" />
            {{ group.name }} <span class="text-xs text-gray-500 dark:text-dark-400">{{ group.platform }}<template v-if="group.images"> · {{ tr('images') }}</template></span>
          </label>
        </fieldset>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
        <div class="flex justify-end gap-2"><button type="button" class="btn btn-secondary" @click="closeDialog">{{ tr('cancel') }}</button><button type="submit" class="btn btn-primary" :disabled="busy">{{ tr('create') }}</button></div>
      </form>
    </BaseDialog>

    <BaseDialog :show="dialog === 'invitations'" :title="tr('inviteMember')" @close="closeDialog">
      <form class="space-y-3" @submit.prevent="sendInvitation">
        <label class="block space-y-1"><span>{{ tr('inviteEmail') }}</span>
          <input v-model.trim="inviteEmail" class="input" type="email" maxlength="255" required autocomplete="off" />
        </label>
        <button class="btn btn-primary btn-sm" type="submit" :disabled="busy">{{ tr('sendInvitation') }}</button>
      </form>
      <section class="mt-4 space-y-2 border-t border-gray-100 pt-3 dark:border-dark-700">
        <h3 class="font-semibold">{{ tr('pendingInvitations') }}</h3>
        <p v-if="!ownerInvites.length" class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noInvitations') }}</p>
        <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="invite in ownerInvites" :key="invite.id" class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
            <div>
              <p>{{ invite.email }}</p>
              <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('researchWorkspace.inviteExpiry', { date: dateFormat.format(new Date(invite.expires_at)) }) }}</p>
            </div>
            <button type="button" class="workspace-link" :disabled="busy" @click="revokeInvitation(invite.id)">{{ tr('revoke') }}</button>
          </li>
        </ul>
      </section>
      <p v-if="dialogError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
    </BaseDialog>

    <BaseDialog :show="dialog === 'rates'" :title="tr('projectRates')" @close="closeDialog">
      <form class="space-y-4" @submit.prevent="saveRates">
        <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('projectRatesHint') }}</p>
        <p v-if="!rateGroups.length && !busy" class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noGroups') }}</p>
        <label v-for="rate in rateGroups" :key="rate.id" class="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span>{{ rate.name }}</span>
          <input v-model="rate.value" class="input !w-32" type="number" min="0" max="1000000" step="any" :placeholder="rate.defaultRate == null ? tr('defaultMultiplier') : `${rate.defaultRate}×`" :disabled="busy" />
        </label>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDialog">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn btn-primary" :disabled="busy || !ratesLoaded">{{ t('common.save') }}</button>
        </div>
      </form>
    </BaseDialog>

    <BaseDialog :show="dialog === 'member'" :title="tr('editMember')" @close="closeDialog">
      <form class="space-y-4" @submit.prevent="saveMember">
        <label class="block space-y-1"><span>{{ tr('name') }}</span><input v-model.trim="memberForm.name" class="input" maxlength="60" required /></label>
        <label class="block space-y-1"><span>{{ tr('baseLimit') }}</span><input v-model.number="memberForm.base_limit" class="input" type="number" min="0" step="0.01" required /></label>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="block space-y-1"><span>{{ tr('weeklyLimit') }}</span><input v-model.number="memberForm.weekly_limit" class="input" type="number" min="0" step="0.01" required /></label>
          <label class="block space-y-1"><span>{{ tr('monthlyLimit') }}</span><input v-model.number="memberForm.monthly_limit" class="input" type="number" min="0" step="0.01" required /></label>
        </div>
        <p class="text-xs text-gray-500 dark:text-dark-400">{{ tr('noLimit') }}</p>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
        <div class="flex justify-end gap-2"><button type="button" class="btn btn-secondary" @click="closeDialog">{{ tr('cancel') }}</button><button type="submit" class="btn btn-primary" :disabled="busy">{{ tr('save') }}</button></div>
      </form>
    </BaseDialog>

    <BaseDialog :show="dialog === 'grant'" :title="tr('grant')" @close="closeDialog">
      <form class="space-y-4" @submit.prevent="allocate">
        <label class="block space-y-1"><span>{{ tr('member') }}</span><select v-model.number="grantForm.user_id" class="input" required>
          <option disabled value="">{{ tr('selectMember') }}</option>
          <option v-for="member in activeMembers" :key="member.id" :value="member.id">{{ member.name }}</option>
        </select></label>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="block space-y-1"><span>{{ tr('amount') }}</span><input v-model.number="grantForm.amount" class="input" type="number" min="0.01" step="0.01" required /></label>
          <label class="block space-y-1"><span>{{ tr('schedule') }}</span><select v-model="grantForm.schedule" class="input"><option v-for="schedule in schedules" :key="schedule" :value="schedule">{{ tr(schedule) }}</option></select></label>
        </div>
        <p class="text-xs text-gray-500 dark:text-dark-400">{{ tr('grantTiming') }}</p>
        <label class="block space-y-1"><span>{{ tr('note') }}</span><input v-model.trim="grantForm.note" class="input" maxlength="120" /></label>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
        <div class="flex justify-end gap-2"><button type="button" class="btn btn-secondary" @click="closeDialog">{{ tr('cancel') }}</button><button type="submit" class="btn btn-primary" :disabled="busy">{{ tr('grant') }}</button></div>
      </form>
    </BaseDialog>

    <BaseDialog :show="dialog === 'manage'" :title="selectedMember?.name || tr('manage')" @close="closeDialog">
      <div v-if="selectedMember" class="space-y-4">
        <div class="flex flex-wrap items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm" @click="openMember(selectedMember)">{{ tr('editMember') }}</button>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="toggleMember">{{ tr(selectedMember.active ? 'pause' : 'resume') }}</button>
          <button type="button" class="btn btn-danger btn-sm" :disabled="busy" @click="confirmDeleteMember(selectedMember)">{{ tr('deleteMember') }}</button>
        </div>
        <section v-if="selectedMember.active && selectedMember.legacy_managed !== false" class="space-y-2 border-b border-gray-100 pb-4 dark:border-dark-700">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="font-semibold">{{ tr('memberWebAccess') }}</h3>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="issueMemberInvite">{{ tr('createInvite') }}</button>
          </div>
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ tr('inviteHelp') }}</p>
          <p v-if="selectedMember.login_code" class="text-sm">{{ tr('loginCode') }} <strong class="font-mono">{{ selectedMember.login_code }}</strong></p>
          <div v-if="inviteInfo" class="space-y-2 rounded-lg bg-primary-50 p-3 dark:bg-primary-900/20">
            <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('researchWorkspace.inviteExpiry', { date: dateFormat.format(new Date(inviteInfo.expires_at)) }) }}</p>
            <div class="flex items-center gap-2">
              <input class="input !w-full min-w-0 font-mono" :value="inviteLink" readonly :aria-label="tr('inviteLink')" />
              <button type="button" class="btn btn-secondary shrink-0" @click="copyInvite">{{ tr('copy') }}</button>
            </div>
          </div>
        </section>
        <h3 class="font-semibold">{{ tr('keys') }}</h3>
        <p v-if="!keys.length" class="text-sm text-gray-500 dark:text-dark-400">{{ tr('noKeys') }}</p>
        <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="key in keys" :key="key.id" class="flex items-center justify-between gap-2 py-2 text-sm">
            <span>{{ key.name }} <small class="text-gray-500 dark:text-dark-400">{{ overview?.groups.find(group => group.id === key.group_id)?.name }}</small></span>
            <div class="flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
              <span>{{ key.status === 'disabled' ? tr('revoked') : t('keys.status.' + key.status) }}</span>
              <button v-if="key.status !== 'disabled'" type="button" class="workspace-link" :disabled="busy" @click="revoke(key)">{{ tr('revoke') }}</button>
            </div>
          </li>
        </ul>
        <form v-if="selectedMember.active && selectedMember.legacy_managed !== false" class="space-y-3" @submit.prevent="issue">
          <label class="block space-y-1"><span>{{ tr('keyName') }}</span><input v-model.trim="keyForm.name" class="input" maxlength="100" required /></label>
          <label class="block space-y-1"><span>{{ tr('groups') }}</span><select v-model.number="keyForm.group_id" class="input" required>
            <option disabled value="">{{ tr('keyGroup') }}</option>
            <option v-for="group in overview?.groups" :key="group.id" :value="group.id">{{ group.name }}</option>
          </select></label>
          <button type="submit" class="btn btn-primary btn-sm" :disabled="busy">{{ tr('issueKey') }}</button>
        </form>
        <div v-if="issuedKey" class="rounded-lg bg-primary-50 p-3 dark:bg-primary-900/20">
          <p class="mb-2 text-sm">{{ tr('keyCreated') }}</p>
          <div class="flex items-center gap-2"><input class="input !w-full font-mono" :value="issuedKey" readonly :aria-label="tr('keys')" /><button type="button" class="btn btn-secondary" @click="copyKey">{{ tr('copy') }}</button></div>
        </div>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
      </div>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ProjectMembershipPanel from '@/components/user/ProjectMembershipPanel.vue'
import ResearchUsageTable from '@/components/user/ResearchUsageTable.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import {
  researchWorkspaces as api, type AdminResearchWorkspace, type ResearchCharge, type ResearchCreateInput, type ResearchGrant,
  type ResearchGrantInput, type ResearchGroup, type ResearchKey, type ResearchMember, type ResearchMemberInput, type ResearchMemberInvite,
  type ResearchOverview, type ResearchSchedule, type ResearchWorkspace, type ProjectInvitationDetails
} from '@/api/researchWorkspaces'

const { t } = useI18n()
const router = useRouter()
const tr = (key: string) => t('researchWorkspace.' + key)
const app = useAppStore()
const authStore = useAuthStore()
const workspaces = ref<(ResearchWorkspace | AdminResearchWorkspace)[]>([])
const overview = ref<ResearchOverview>()
const workspaceID = ref(0)
const selectedWorkspace = computed(() => workspaces.value.find(item => item.id === workspaceID.value))
const selectedAdminWorkspace = computed(() => {
  const item = selectedWorkspace.value
  return item && 'owner_id' in item ? item : undefined
})
const canManage = computed(() => !authStore.isAdmin || selectedAdminWorkspace.value?.owner_id === authStore.user?.id)
const readAPI = computed(() => authStore.isAdmin ? api.admin : api)
const loading = ref(true)
const loadError = ref('')
const busy = ref(false)
const dialogError = ref('')
const dialog = ref<'create' | 'member' | 'grant' | 'manage' | 'delete' | 'deleteMember' | 'deleteAllocation' | 'invitations' | 'rates'>()
const memberContent = ref(false)
const inviteEmail = ref('')
const ownerInvites = ref<ProjectInvitationDetails[]>([])
const rateGroups = ref<{ id: number; name: string; defaultRate?: number; value: number | string }[]>([])
const ratesLoaded = ref(false)
const pendingDelete = ref<AdminResearchWorkspace>()
const pendingAllocation = ref<ResearchGrant>()
const selectedMember = ref<ResearchMember>()
const platformGroups = ref<ResearchGroup[]>([])
const createForm = reactive<ResearchCreateInput>({ owner_email: '', name: '', group_ids: [] })
const memberForm = reactive<ResearchMemberInput>({ name: '', base_limit: 0, weekly_limit: 0, monthly_limit: 0 })
const grantForm = reactive<Omit<ResearchGrantInput, 'user_id'> & { user_id: number | '' }>({ user_id: '', amount: 0, schedule: 'once', note: '' })
const keyForm = reactive<{ name: string; group_id: number | '' }>({ name: '', group_id: '' })
const keys = ref<ResearchKey[]>([])
const issuedKey = ref('')
const inviteInfo = ref<ResearchMemberInvite>()
const inviteLink = computed(() => {
  if (!inviteInfo.value) return ''
  const url = new URL(router.resolve({ name: 'ResearchMember' }).href, window.location.origin)
  url.hash = new URLSearchParams({ invite: inviteInfo.value.invite_token }).toString()
  return url.href
})
const activeMembers = computed(() => overview.value?.members.filter(member => member.active) ?? [])
const memberOrder = ref<'cost' | 'tokens'>('cost')
const sortedMembers = computed(() => [...(overview.value?.members ?? [])].sort((left, right) => {
  const tokenOrder = memberOrder.value === 'tokens'
  return (tokenOrder ? right.month_tokens - left.month_tokens : right.month_used - left.month_used) || left.id - right.id
}))
const sections = ['members', 'usage', 'grants'] as const
const schedules: ResearchSchedule[] = ['once', 'weekly', 'monthly']
const section = ref<typeof sections[number]>('members')
const usage = ref<ResearchCharge[]>([])
const usageMember = ref(0)
const usageModel = ref('')
const usageLoading = ref(false)
const refreshingUsage = ref(false)
let overviewQuery = 0
const hasMoreUsage = ref(false)
let usageQuery = 0
const costFormat = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD' })
const chargeFormat = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 8 })
const numberFormat = new Intl.NumberFormat()
const dateFormat = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai', dateStyle: 'short', timeStyle: 'medium' })
const money = (amount: number) => costFormat.format(amount)
const chargeMoney = (amount: number) => chargeFormat.format(amount)
const spendMoney = (amount: number) => amount > 0 && amount < 0.01 ? chargeMoney(amount) : money(amount)
const formatCount = (value: number) => numberFormat.format(value)
const countLabel = (key: string, count: number) => t('researchWorkspace.' + key, { count: formatCount(count) })
const tokenLabel = (tokens: number, missing: number) => missing && !tokens
  ? tr('missingTokens')
  : countLabel(missing ? 'partialTokens' : 'tokenCount', tokens)

function workspaceLabel(item: ResearchWorkspace | AdminResearchWorkspace) {
  return 'owner_email' in item ? `${item.name} (${item.owner_email} · #${item.id})` : item.name
}

function errorMessage(error: unknown, fallback = tr('error')) {
  if (typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string') return error.message
  return fallback
}

async function refresh() {
  const id = workspaceID.value
  if (!id) return
  const query = ++overviewQuery
  const latest = await readAPI.value.overview(id)
  if (id === workspaceID.value && query === overviewQuery) overview.value = latest
}

async function refreshUsage() {
  refreshingUsage.value = true
  try {
    await refresh()
    if (section.value === 'usage') await loadUsage()
  } catch (error) {
    app.showError(errorMessage(error, tr('loadFailed')))
  } finally {
    refreshingUsage.value = false
  }
}

async function initialize(preferred?: number) {
  loading.value = true
  loadError.value = ''
  workspaces.value = []
  workspaceID.value = 0
  overview.value = undefined
  try {
    workspaces.value = await readAPI.value.list()
    workspaceID.value = workspaces.value.find(item => item.id === preferred)?.id ?? workspaces.value[0]?.id ?? 0
    await changeWorkspace()
  } catch (error) {
    loadError.value = errorMessage(error, tr('loadFailed'))
  } finally {
    loading.value = false
  }
}

async function changeWorkspace() {
  const id = workspaceID.value
  overview.value = undefined
  section.value = 'members'
  usageMember.value = 0
  usageModel.value = ''
  usageQuery += 1
  usageLoading.value = false
  usage.value = []
  hasMoreUsage.value = false
  loadError.value = ''
  try {
    await refresh()
  } catch (error) {
    if (id === workspaceID.value) loadError.value = errorMessage(error, tr('loadFailed'))
  }
}

function selectSection(next: typeof sections[number]) {
  section.value = next
  if (next === 'usage') void loadUsage()
}

function showMemberUsage(member: ResearchMember) {
  usageMember.value = member.id
  usageModel.value = ''
  selectSection('usage')
}

async function loadUsage(append = false) {
  const query = ++usageQuery
  usageLoading.value = true
  if (!append) usage.value = []
  try {
    const rows = await readAPI.value.usage(workspaceID.value, {
      member: usageMember.value || undefined, model: usageModel.value || undefined,
      before: append ? usage.value.at(-1)?.id : undefined
    })
    if (query !== usageQuery) return
    usage.value = append ? [...usage.value, ...rows] : rows
    hasMoreUsage.value = rows.length === 50
  } catch (error) {
    if (query === usageQuery) app.showError(errorMessage(error))
  } finally {
    if (query === usageQuery) usageLoading.value = false
  }
}

function closeDialog() {
  if (busy.value) return
  if (dialog.value === 'deleteMember') selectedMember.value = undefined
  dialog.value = undefined
  dialogError.value = ''
  pendingDelete.value = undefined
  pendingAllocation.value = undefined
  issuedKey.value = ''
  inviteInfo.value = undefined
}

async function execute(work: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  dialogError.value = ''
  try {
    await work()
  } catch (error) {
    const message = errorMessage(error)
    if (dialog.value) dialogError.value = message
    else app.showError(message)
  } finally {
    busy.value = false
  }
}

async function openCreate() {
  dialogError.value = ''
  createForm.owner_email = authStore.user?.email ?? ''
  dialog.value = 'create'
  await execute(async () => { platformGroups.value = await api.groups() })
}

function createWorkspace() {
  return execute(async () => {
    const workspace = await api.create(createForm)
    dialog.value = undefined
    createForm.name = ''
    createForm.group_ids = []
    app.showSuccess(tr('saved'))
    await initialize(workspace.id)
  })
}

function openDelete(workspace: AdminResearchWorkspace) {
  dialogError.value = ''
  pendingDelete.value = workspace
  dialog.value = 'delete'
}

function deleteWorkspace() {
  const workspace = pendingDelete.value
  if (!workspace) return
  return execute(async () => {
    await api.admin.remove(workspace.id)
    dialog.value = undefined
    pendingDelete.value = undefined
    app.showSuccess(tr('workspaceDeleted'))
    await initialize()
  })
}

function openInvitations() {
  const id = workspaceID.value
  inviteEmail.value = ''
  ownerInvites.value = []
  dialog.value = 'invitations'
  return execute(async () => {
    ownerInvites.value = await api.listInvitations(id)
  })
}

function sendInvitation() {
  const id = workspaceID.value
  const email = inviteEmail.value.trim()
  if (!/^[^@\s]+@qq\.com$/i.test(email)) {
    dialogError.value = tr('inviteEmailInvalid')
    return
  }
  return execute(async () => {
    await api.inviteByEmail(id, email)
    inviteEmail.value = ''
    app.showSuccess(tr('invitationSent'))
    ownerInvites.value = await api.listInvitations(id)
  })
}

function revokeInvitation(invite: number) {
  const id = workspaceID.value
  return execute(async () => {
    await api.revokeInvitation(id, invite)
    ownerInvites.value = ownerInvites.value.filter((item) => item.id !== invite)
  })
}

function openRates() {
  const id = workspaceID.value
  const groups = overview.value?.groups ?? []
  rateGroups.value = []
  ratesLoaded.value = false
  dialog.value = 'rates'
  return execute(async () => {
    const rates = await api.admin.rates(id)
    const byGroup = new Map(rates.map((item) => [item.group_id, item.rate_multiplier]))
    rateGroups.value = groups.map((group) => ({
      id: group.id,
      name: group.name,
      defaultRate: group.default_rate_multiplier,
      value: byGroup.get(group.id) ?? ''
    }))
    const currentGroupIDs = new Set(groups.map((group) => group.id))
    for (const rate of rates) {
      if (!currentGroupIDs.has(rate.group_id)) {
        rateGroups.value.push({ id: rate.group_id, name: t('researchWorkspace.unavailableGroup', { id: rate.group_id }), value: rate.rate_multiplier })
      }
    }
    ratesLoaded.value = true
  })
}

function saveRates() {
  if (!ratesLoaded.value) return
  const id = workspaceID.value
  return execute(async () => {
    const rates = rateGroups.value.filter((group) => group.value !== '').map((group) => ({
      group_id: group.id,
      rate_multiplier: Number(group.value)
    }))
    await api.admin.saveRates(id, rates)
    dialog.value = undefined
    app.showSuccess(tr('saved'))
  })
}

function openMember(member: ResearchMember) {
  dialogError.value = ''
  issuedKey.value = ''
  inviteInfo.value = undefined
  selectedMember.value = member
  Object.assign(memberForm, {
    name: member.name, base_limit: member.base_limit,
    weekly_limit: member.weekly_limit, monthly_limit: member.monthly_limit
  })
  dialog.value = 'member'
}

function saveMember() {
  const member = selectedMember.value
  if (!member) return
  return execute(async () => {
    await api.saveMember(workspaceID.value, member.id, memberForm)
    dialog.value = undefined
    await refresh()
    app.showSuccess(tr('saved'))
  })
}

function openGrant(member?: ResearchMember) {
  dialogError.value = ''
  Object.assign(grantForm, { user_id: member?.id ?? '', amount: 0, schedule: 'once', note: '' })
  dialog.value = 'grant'
}

function allocate() {
  return execute(async () => {
    if (!grantForm.user_id) return
    await api.grant(workspaceID.value, { ...grantForm, user_id: grantForm.user_id })
    dialog.value = undefined
    await refresh()
    app.showSuccess(tr('saved'))
  })
}

function confirmReclaim(row: ResearchGrant) {
  if (!window.confirm(tr('reclaimConfirm'))) return
  return execute(async () => {
    await api.reclaim(workspaceID.value, row.id)
    await refresh()
  })
}

function confirmDeleteAllocation(row: ResearchGrant) {
  dialogError.value = ''
  pendingAllocation.value = row
  dialog.value = 'deleteAllocation'
}

function deleteAllocation() {
  return execute(async () => {
    const row = pendingAllocation.value
    const id = workspaceID.value
    if (!canManage.value || !row || !overview.value?.grants.some(grant => grant.id === row.id)) return
    await api.deleteAllocationRecord(id, row.id)
    dialog.value = undefined
    pendingAllocation.value = undefined
    if (overview.value?.id === id) overview.value.grants = overview.value.grants.filter(grant => grant.id !== row.id)
    app.showSuccess(tr('allocationDeleted'))
    await refresh()
  })
}

function confirmCancel(row: ResearchGrant) {
  if (!window.confirm(tr('cancelConfirm'))) return
  return execute(async () => {
    await api.cancelRule(workspaceID.value, row.rule_id)
    await refresh()
  })
}

function openManage(member: ResearchMember) {
  issuedKey.value = ''
  inviteInfo.value = undefined
  keys.value = []
  selectedMember.value = member
  keyForm.name = ''
  keyForm.group_id = ''
  dialog.value = 'manage'
  return execute(async () => { keys.value = await api.keys(workspaceID.value, member.id) })
}

function toggleMember() {
  return execute(async () => {
    const member = selectedMember.value
    if (!member) return
    await api.setActive(workspaceID.value, member.id, !member.active)
    inviteInfo.value = undefined
    await refresh()
    selectedMember.value = overview.value?.members.find(item => item.id === member.id)
  })
}

function issueMemberInvite() {
  return execute(async () => {
    const member = selectedMember.value
    if (member?.active) inviteInfo.value = await api.invite(workspaceID.value, member.id)
  })
}

function confirmDeleteMember(member: ResearchMember) {
  selectedMember.value = member
  dialogError.value = ''
  issuedKey.value = ''
  inviteInfo.value = undefined
  dialog.value = 'deleteMember'
}

function deleteMember() {
  const member = selectedMember.value
  if (!member) return
  const id = workspaceID.value
  return execute(async () => {
    await readAPI.value.deleteMember(id, member.id)
    dialog.value = undefined
    selectedMember.value = undefined
    if (id === workspaceID.value) {
      const latest = overview.value
      if (latest) latest.members = latest.members.filter(item => item.id !== member.id)
      await refreshUsage()
    }
  })
}

async function copyInvite() {
  try {
    await navigator.clipboard.writeText(inviteLink.value)
    app.showSuccess(tr('copied'))
  } catch {
    dialogError.value = tr('copyInviteFailed')
  }
}

function issue() {
  return execute(async () => {
    const member = selectedMember.value
    if (!member || !keyForm.group_id) return
    const key = await api.issueKey(workspaceID.value, member.id, { name: keyForm.name, group_id: keyForm.group_id })
    issuedKey.value = key.key ?? ''
    keyForm.name = ''
    keys.value = await api.keys(workspaceID.value, member.id)
  })
}

function revoke(key: ResearchKey) {
  if (!window.confirm(tr('revokeConfirm'))) return
  return execute(async () => {
    const member = selectedMember.value
    if (!member) return
    await api.revokeKey(workspaceID.value, member.id, key.id)
    issuedKey.value = ''
    keys.value = await api.keys(workspaceID.value, member.id)
  })
}

async function copyKey() {
  try {
    await navigator.clipboard.writeText(issuedKey.value)
    app.showSuccess(tr('copied'))
  } catch {
    dialogError.value = tr('copyFailed')
  }
}

onMounted(() => void initialize())
</script>

<style scoped>
.workspace-table {
  @apply w-full min-w-[36rem] text-left text-sm;
}
.workspace-table th {
  @apply whitespace-nowrap bg-gray-50 px-4 py-2 text-xs font-medium text-gray-600 dark:bg-dark-800 dark:text-dark-300;
}
.workspace-table td {
  @apply border-t border-gray-100 px-4 py-2.5 dark:border-dark-700;
}
.workspace-link {
  @apply whitespace-nowrap text-sm font-medium text-primary-700 hover:underline dark:text-primary-300;
}
@media (max-width: 639px) {
  .member-table, .allocation-table {
    @apply block min-w-0;
  }
  .member-table thead, .allocation-table thead {
    @apply sr-only;
  }
  .member-table tbody, .allocation-table tbody {
    @apply block;
  }
  .member-table tr, .allocation-table tr {
    @apply grid grid-cols-2 gap-3 border-t border-gray-100 px-4 py-3 dark:border-dark-700;
  }
  .member-table td, .allocation-table td {
    @apply min-w-0 break-words border-0 p-0;
  }
  .allocation-table td:first-child {
    @apply col-start-2 row-start-1 text-right text-gray-500 dark:text-dark-400;
  }
  .allocation-table td:nth-child(2) {
    @apply col-start-1 row-start-1 font-medium;
  }
  .allocation-table td:nth-child(3), .allocation-table td:nth-child(6) {
    @apply col-span-2;
  }
  .allocation-table td:nth-child(5) {
    @apply text-right;
  }
  .allocation-table .workspace-link {
    @apply py-1.5;
  }
  .member-table td:nth-child(4) {
    @apply col-start-2 row-start-1 text-right;
  }
  .member-table td:last-child {
    @apply col-span-2;
  }
}
</style>

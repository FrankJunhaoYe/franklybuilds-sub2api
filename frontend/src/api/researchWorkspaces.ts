import { apiClient } from './client'

export interface ResearchWorkspace {
  id: number
  name: string
  monthly_budget: number
  project_budget: number
}

export interface AdminResearchWorkspace extends ResearchWorkspace {
  owner_id: number
  owner_email: string
}

export interface ResearchGroup {
  id: number
  name: string
  platform: string
  images: boolean
  rate_multiplier?: number
  default_rate_multiplier?: number
  description?: string | null
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
}

export interface ResearchMemberInput {
  name: string
  base_limit: number
  weekly_limit: number
  monthly_limit: number
}

export interface ResearchMember extends ResearchMemberInput {
  id: number
  legacy_managed?: boolean
  login_code: string
  active: boolean
  available: number
  week_used: number
  month_used: number
  week_tokens: number
  week_missing_token_requests: number
  month_tokens: number
  month_requests: number
  month_missing_token_requests: number
}

export type ResearchSchedule = 'once' | 'weekly' | 'monthly'

export interface ResearchGrantInput {
  user_id: number
  amount: number
  schedule: ResearchSchedule
  note: string
}

export interface ResearchGrant extends ResearchGrantInput {
  id: number
  rule_id: number
  member: string
  period_start: string
  available: number
  issued: boolean
  cancelled: boolean
}

export interface ResearchOverview extends ResearchWorkspace {
  month: string
  used: number
  remaining: number
  owner_balance: number
  month_tokens: number
  month_requests: number
  month_missing_token_requests: number
  base_unallocated: number
  project_unallocated: number
  members: ResearchMember[]
  groups: ResearchGroup[]
  grants: ResearchGrant[]
}

export interface ResearchCharge {
  id: number
  user_id: number
  member: string
  model: string
  key_name: string
  request_id: string
  amount: number
  created_at: string
  input_tokens: number | null
  output_tokens: number | null
  cache_creation_tokens: number | null
  cache_read_tokens: number | null
  total_tokens: number | null
  image_count: number | null
}

export interface ResearchKey {
  id: number
  name: string
  group_id: number
  status: string
  key?: string
}

export interface ResearchMemberInvite {
  login_code: string
  invite_token: string
  expires_at: string
}

export interface ProjectInvitation {
  id: number
  workspace_id: number
  workspace_name: string
  expires_at: string
}

export interface ProjectInvitationDetails extends ProjectInvitation {
  email: string
}

export interface ProjectMembership {
  id: number
  name: string
  active: boolean
  available: number
  entitlement: number
  groups: ResearchGroup[]
}

export interface ProjectMemberHome {
  workspace: ProjectMembership | null
  invites: ProjectInvitation[]
}

export interface ProjectGroupRate {
  group_id: number
  rate_multiplier: number
}

export interface ResearchCreateInput {
  owner_email: string
  name: string
  monthly_budget: number
  project_budget: number
  group_ids: number[]
}

const root = '/research-workspaces'
const adminRoot = '/admin' + root
const path = (workspace: number) => `${root}/${workspace}`
const adminPath = (workspace: number) => `${adminRoot}/${workspace}`
const members = (workspace: number, member?: number) => `${path(workspace)}/members${member ? '/' + member : ''}`
const invitations = (workspace: number) => `${path(workspace)}/invitations`
export const projectInvitation = (token: string) =>
  apiClient.post<ProjectInvitationDetails>('/auth/project-invitation', { token }).then(({ data }) => data)
type UsageFilters = { member?: number; model?: string; before?: number }

export const researchWorkspaces = {
  me: () => apiClient.get<ProjectMemberHome>(root + '/me').then(({ data }) => data),
  myUsage: (params: UsageFilters) =>
    apiClient.get<ResearchCharge[]>(root + '/me/usage', { params }).then(({ data }) => data),
  leave: () => apiClient.delete(root + '/me'),
  inviteByEmail: (workspace: number, email: string) => apiClient.post(invitations(workspace), { email }),
  listInvitations: (workspace: number) =>
    apiClient.get<ProjectInvitationDetails[]>(invitations(workspace)).then(({ data }) => data),
  revokeInvitation: (workspace: number, invite: number) => apiClient.delete(`${invitations(workspace)}/${invite}`),
  resendInvitation: (invite: number) => apiClient.post(`${root}/invitations/${invite}/resend`),
  acceptInvitation: (invite: number, token: string) =>
    apiClient.post(`${root}/invitations/${invite}/accept`, { token }),
  list: () => apiClient.get<ResearchWorkspace[]>(root).then(({ data }) => data),
  admin: {
    list: () => apiClient.get<AdminResearchWorkspace[]>(adminRoot).then(({ data }) => data),
    overview: (workspace: number) => apiClient.get<ResearchOverview>(adminPath(workspace)).then(({ data }) => data),
    usage: (workspace: number, params: UsageFilters) =>
      apiClient.get<ResearchCharge[]>(adminPath(workspace) + '/usage', { params }).then(({ data }) => data),
    remove: (workspace: number) => apiClient.delete(adminPath(workspace)),
    rates: (workspace: number) =>
      apiClient.get<ProjectGroupRate[]>(adminPath(workspace) + '/rates').then(({ data }) => data),
    saveRates: (workspace: number, rates: ProjectGroupRate[]) =>
      apiClient.put(adminPath(workspace) + '/rates', { rates }),
    deleteMember: (workspace: number, member: number) => apiClient.delete(`${adminPath(workspace)}/members/${member}`)
  },
  groups: () => apiClient.get<ResearchGroup[]>(adminRoot + '/groups').then(({ data }) => data),
  create: (input: ResearchCreateInput) => apiClient.post<ResearchWorkspace>(adminRoot, input).then(({ data }) => data),
  overview: (workspace: number) => apiClient.get<ResearchOverview>(path(workspace)).then(({ data }) => data),
  usage: (workspace: number, params: UsageFilters) =>
    apiClient.get<ResearchCharge[]>(path(workspace) + '/usage', { params }).then(({ data }) => data),
  saveMember: (workspace: number, member: number | undefined, input: ResearchMemberInput) =>
    member ? apiClient.put(members(workspace, member), input) : apiClient.post(members(workspace), input),
  setActive: (workspace: number, member: number, active: boolean) =>
    apiClient.put(members(workspace, member) + '/status', { active }),
  deleteMember: (workspace: number, member: number) => apiClient.delete(members(workspace, member)),
  invite: (workspace: number, member: number) =>
    apiClient.post<ResearchMemberInvite>(members(workspace, member) + '/invite').then(({ data }) => data),
  keys: (workspace: number, member: number) =>
    apiClient.get<ResearchKey[]>(members(workspace, member) + '/keys').then(({ data }) => data),
  issueKey: (workspace: number, member: number, input: { name: string; group_id: number }) =>
    apiClient.post<ResearchKey>(members(workspace, member) + '/keys', input).then(({ data }) => data),
  revokeKey: (workspace: number, member: number, key: number) =>
    apiClient.delete(members(workspace, member) + '/keys/' + key),
  grant: (workspace: number, input: ResearchGrantInput) => apiClient.post(path(workspace) + '/grants', input),
  reclaim: (workspace: number, allocation: number) => apiClient.delete(path(workspace) + '/allocations/' + allocation),
  cancelRule: (workspace: number, rule: number) => apiClient.delete(path(workspace) + '/rules/' + rule)
}

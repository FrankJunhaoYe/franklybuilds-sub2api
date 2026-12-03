import { buildApiUrl } from './url'
import type { ResearchCharge, ResearchGroup, ResearchMember } from './researchWorkspaces'
import type { ApiKey, ApiResponse, CreateApiKeyRequest, UpdateApiKeyRequest } from '@/types'

const researchMemberPath = '/research-member'
const sessionKey = 'research_member_session'

interface MemberSession {
  login_code: string
  access_token: string
  expires_at: string
}

export interface MemberProfile {
  login_code: string
  workspace_name: string
  member: ResearchMember
}

export type MemberApiKey = Omit<ApiKey, 'status'> & { status: ApiKey['status'] | 'disabled' }

export interface MemberKeys {
  groups: ResearchGroup[]
  keys: MemberApiKey[]
}

export class ResearchMemberError extends Error {
  constructor(
    public readonly status: number,
    public readonly reason?: string,
    message?: string
  ) {
    super(message)
  }
}

async function request<T>(
  path: string,
  options: { token?: string; method?: 'POST' | 'PUT' | 'DELETE'; body?: object } = {}
): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' })
  if (options.token) headers.set('Authorization', 'Bearer ' + options.token)
  if (options.body) headers.set('Content-Type', 'application/json')
  const response = await fetch(buildApiUrl(researchMemberPath + path), {
    method: options.method ?? 'GET',
    headers,
    credentials: 'omit',
    cache: 'no-store',
    body: options.body ? JSON.stringify(options.body) : undefined
  })
  const result = (await response.json().catch(() => null)) as (ApiResponse<T> & { reason?: string }) | null
  if (!response.ok || result?.code !== 0) {
    throw new ResearchMemberError(response.status, result?.reason, result?.message)
  }
  return result.data
}

export const researchMember = {
  activate: (invite_token: string, password: string) =>
    request<MemberSession>('/activate', { method: 'POST', body: { invite_token, password } }),
  login: (login_code: string, password: string) =>
    request<MemberSession>('/login', { method: 'POST', body: { login_code, password } }),
  logout: (token: string) => request<null>('/logout', { token, method: 'POST' }),
  profile: (token: string) => request<MemberProfile>('/me', { token }),
  keys: (token: string) => request<MemberKeys>('/keys', { token }),
  createKey: (token: string, body: CreateApiKeyRequest & { group_id: number }) =>
    request<ApiKey>('/keys', { token, method: 'POST', body }),
  getKey: (token: string, id: number) => request<ApiKey>('/keys/' + id, { token }),
  updateKey: (token: string, id: number, body: UpdateApiKeyRequest) =>
    request<ApiKey>('/keys/' + id, { token, method: 'PUT', body }),
  deleteKey: (token: string, id: number) =>
    request<{ message: string }>('/keys/' + id, { token, method: 'DELETE' }),
  usage: (token: string, before?: number) =>
    request<ResearchCharge[]>('/usage' + (before ? '?before=' + before : ''), { token })
}

export function getResearchMemberToken() {
  try {
    return sessionStorage.getItem(sessionKey) ?? ''
  } catch {
    return ''
  }
}

export function setResearchMemberToken(token: string) {
  try {
    if (token) sessionStorage.setItem(sessionKey, token)
    else sessionStorage.removeItem(sessionKey)
  } catch {
    // The current tab can still use its in-memory session.
  }
}

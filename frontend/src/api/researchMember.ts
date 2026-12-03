import { buildApiUrl } from './url'
import type { ResearchCharge, ResearchGroup, ResearchKey, ResearchMember } from './researchWorkspaces'
import type { ApiResponse } from '@/types'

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

interface MemberKeys {
  groups: ResearchGroup[]
  keys: ResearchKey[]
}

export class ResearchMemberError extends Error {
  constructor(
    public readonly status: number,
    public readonly reason?: string
  ) {
    super(reason)
  }
}

async function request<T>(path: string, options: { token?: string; post?: object } = {}): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' })
  if (options.token) headers.set('Authorization', 'Bearer ' + options.token)
  if (options.post) headers.set('Content-Type', 'application/json')
  const response = await fetch(buildApiUrl(researchMemberPath + path), {
    method: options.post ? 'POST' : 'GET',
    headers,
    credentials: 'omit',
    cache: 'no-store',
    body: options.post ? JSON.stringify(options.post) : undefined
  })
  const result = (await response.json().catch(() => null)) as (ApiResponse<T> & { reason?: string }) | null
  if (!response.ok || result?.code !== 0) {
    throw new ResearchMemberError(response.status, result?.reason)
  }
  return result.data
}

export const researchMember = {
  activate: (invite_token: string, password: string) => request<MemberSession>('/activate', { post: { invite_token, password } }),
  login: (login_code: string, password: string) => request<MemberSession>('/login', { post: { login_code, password } }),
  logout: (token: string) => request<null>('/logout', { token, post: {} }),
  profile: (token: string) => request<MemberProfile>('/me', { token }),
  keys: (token: string) => request<MemberKeys>('/keys', { token }),
  issueKey: (token: string, name: string, group_id: number) =>
    request<ResearchKey>('/keys', { token, post: { name, group_id } }),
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

import type { LocationQuery, RouteLocationRaw } from 'vue-router'

const tokenParam = 'project_invite'

export function projectInvitationToken(route: { hash?: string; query: LocationQuery }): string {
  const fragmentToken = new URLSearchParams(route.hash?.slice(1)).get(tokenParam)
  const queryToken = route.query[tokenParam]
  return fragmentToken || (typeof queryToken === 'string' ? queryToken : '')
}

export function projectInvitationRoute(path: '/register' | '/login' | '/research-workspaces', token: string): RouteLocationRaw {
  return { path, hash: token ? '#' + new URLSearchParams({ [tokenParam]: token }).toString() : '' }
}

import { apiGet, apiPost, apiPut } from '@/lib/api'
import type { LoginResult } from './auth'

const auth = '/api/v1/auth/oidc/'
const admin = '/api/v1/admin/oidc'

export type OIDCRule = { group: string; role: 'viewer' | 'editor'; projectId: string }
export type OIDCSettings = {
  enabled: boolean
  configured: boolean
  name: string
  issuer: string
  clientId: string
  redirectUrl: string
  groupsClaim: string
  sessionMinutes: number
  accounts: number
  sessions: number
  revision: number
  rules: OIDCRule[]
}

export const oidcInfo = () => apiGet<{ name: string; enabled: boolean }>(auth + 'info')

export async function startOIDC() {
  const result = await apiPost<{ url: string }>(auth + 'start', {})
  const target = new URL(result.url)
  if (target.protocol !== 'https:' || target.username || target.password || target.hash) throw new Error()
  window.location.assign(target.href)
}

export async function finishOIDC() {
  const q = new URLSearchParams(window.location.search)
  // Keep codes out of history, local storage and error messages.
  window.history.replaceState(window.history.state, '', window.location.pathname)
  if (q.has('error') || !q.get('state') || !q.get('code') ||
      ['code', 'state', 'iss'].some(k => q.getAll(k).length > 1)) throw new Error()
  return apiPost<LoginResult>(auth + 'callback', {
    code: q.get('code'), state: q.get('state'), iss: q.get('iss') ?? '',
  }, 20_000)
}

export const oidcSettings = () => apiGet<OIDCSettings>(admin)
export const oidcCheck = () => apiPost(admin + '/discover', {})
export const saveMappings = (revision: number, rules: OIDCRule[], revoke: boolean) =>
  apiPut<OIDCSettings>(admin, { revision, rules, revoke })

import axios from 'axios'

const TOKEN_KEY = 'cilikube_token'
const CLUSTER_KEY = 'cilikube_cluster'

export const getToken = () => localStorage.getItem(TOKEN_KEY)
export const setToken = (token: string) => localStorage.setItem(TOKEN_KEY, token)
export function clearToken() {
  localStorage.removeItem('cilikube_user')
  localStorage.removeItem(TOKEN_KEY)
}

// A new tab may inherit the last choice. Once open it owns its target, even
// when another tab switches clusters or changes the server-side default.
let clusterRequests = new AbortController()

export function getClusterId() {
  const selected = sessionStorage.getItem(CLUSTER_KEY)
  if (selected !== null) return selected
  const initial = localStorage.getItem(CLUSTER_KEY) || ''
  sessionStorage.setItem(CLUSTER_KEY, initial)
  return initial
}

export function setClusterId(id: string, remember = true) {
  if (id !== getClusterId()) {
    clusterRequests.abort()
    clusterRequests = new AbortController()
  }
  sessionStorage.setItem(CLUSTER_KEY, id)
  if (remember) localStorage.setItem(CLUSTER_KEY, id)
}

export const api = axios.create({
  baseURL: import.meta.env.VITE_BASE_API || '',
  timeout: 15000,
})

api.interceptors.request.use((config) => {
  const token = getToken()
  if (token && !config.url?.startsWith('/api/v1/auth/oidc/') && config.url !== '/api/v1/auth/login' && config.url !== '/api/v1/auth/mfa/verify') {
    config.headers.Authorization = `Bearer ${token}`
  }

  const url = config.url || ''
  const path = url.split('?')[0]
  // Match the API root only. A resource can itself be named "clusters" or "admin".
  const scoped = path.startsWith('/api/v1/') &&
    !/^\/api\/v1\/(auth|clusters|admin|audit|settings|profile|environments|provision|me|system|showcase|plugins|nav|approvals)(?:\/|$)/.test(path) &&
    !path.startsWith('/api/v1/helm/repo')
  if (scoped) {
    const target = config.params?.clusterId ?? getClusterId()
    const reading = config.method === 'get' || config.method === 'head'
    if (!target && !reading) throw new Error('Select a cluster before making changes.')
    if (target) config.params = { ...config.params, clusterId: target }
    if (reading && !config.signal) config.signal = clusterRequests.signal
  }

  return config
})

api.interceptors.response.use(
  (response) => response,
  (error) => {
    // An expired request can resolve after a different session has started.
    const currentToken = getToken()
    if (error.response?.status === 401 && currentToken &&
      error.config?.headers?.Authorization === 'Bearer ' + currentToken) {
      clearToken()
      if (!window.location.pathname.startsWith('/login')) {
        window.location.href = '/login'
      }
    }
    // Axios rejects before the envelope check below, so without this every failure
    // surfaces as "Request failed with status code NNN" and the server's reason is lost.
    const body = error.response?.data
    if (body && typeof body === 'object') {
      const message = (body as { message?: string }).message
      const details = (body as { details?: string }).details
      const combined = [message, details].filter(Boolean).join(': ')
      if (combined) error.message = combined
    }
    return Promise.reject(error)
  },
)

export type ApiEnvelope<T> = {
  code: number
  data: T
  message: string
}

export async function apiGet<T>(url: string, params?: Record<string, unknown>, signal?: AbortSignal) {
  const res = await api.get<ApiEnvelope<T>>(url, { params, signal })
  if (res.data.code !== 0 && res.data.code !== 200) {
    throw new Error(res.data.message || 'Request failed')
  }
  return res.data.data
}

export async function apiPost<T>(url: string, data?: unknown, timeout?: number, signal?: AbortSignal) {
  const res = await api.post<ApiEnvelope<T>>(url, data, { timeout, signal })
  if (res.data.code !== 0 && res.data.code !== 200) {
    throw new Error(res.data.message || 'Request failed')
  }
  return res.data.data
}

export async function apiDelete<T>(url: string, params?: Record<string, unknown>) {
  const res = await api.delete<ApiEnvelope<T>>(url, { params })
  if (res.data.code !== 0 && res.data.code !== 200) {
    throw new Error(res.data.message || 'Request failed')
  }
  return res.data.data
}

export async function apiPatch<T>(url: string, data?: unknown) {
  const res = await api.patch<ApiEnvelope<T>>(url, data)
  if (res.data.code !== 0 && res.data.code !== 200) {
    throw new Error(res.data.message || 'Request failed')
  }
  return res.data.data
}

export async function apiPut<T>(url: string, data?: unknown, params?: Record<string, unknown>) {
  const res = await api.put<ApiEnvelope<T>>(url, data, { params })
  if (res.data.code !== 0 && res.data.code !== 200) {
    throw new Error(res.data.message || 'Request failed')
  }
  return res.data.data
}

export function accessDenied(error: unknown) {
  return axios.isAxiosError(error) && (error.response?.status === 401 || error.response?.status === 403)
}

export function hidePreviousResults(error: unknown) {
  return accessDenied(error) || (axios.isAxiosError(error) && error.response?.status === 404)
}

import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { useQueryClient } from '@tanstack/react-query'
import {
  logout as logoutApi,
  type LoginResult,
  type UserInfo,
} from '@/api/auth'
import { clearToken, getToken, setToken } from '@/lib/api'
import { clearResourceVisits } from '@/lib/resourceView'
import {
  canDeleteResource,
  canEdit,
  canExecPods,
  canMutateResource,
  checkResourcePermission,
  isAdmin,
  isViewerOnly,
  userRoles,
  type ResourceAction,
} from '@/lib/permissions'
import { AuthContext, type SignInNotice } from './auth'

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const [signInNotice, setSignInNotice] = useState<SignInNotice>()
  const [token, setTokenState] = useState(() => getToken())
  const [user, setUser] = useState<UserInfo | null>(() => {
    try {
      const raw = token && localStorage.getItem('cilikube_user')
      return raw ? JSON.parse(raw) as UserInfo : null
    } catch {
      return null
    }
  })

  useEffect(() => {
    // Remove remnants from clients that used to persist the old password.
    sessionStorage.removeItem('cilikube_pending_old_pw')
    function sync(event: StorageEvent) {
      if (event.storageArea !== localStorage || (event.key && event.key !== 'cilikube_token')) return
      if (getToken() === token) return
      // Rebuild permissions, open dialogs and cached data when another tab
      // replaces the login. A cluster change alone stays local to its tab.
      queryClient.clear()
      window.location.reload()
    }
    window.addEventListener('storage', sync)
    return () => window.removeEventListener('storage', sync)
  }, [queryClient, token])

  const applySession = useCallback((result: LoginResult) => {
    if (result.mfa_required || !result.token || !result.user) throw new Error('Sign-in is incomplete')
    clearResourceVisits()
    queryClient.clear()
    localStorage.setItem('cilikube_user', JSON.stringify(result.user))
    setToken(result.token)
    setSignInNotice(undefined)
    setTokenState(result.token)
    setUser(result.user)
  }, [queryClient])

  const clearSession = useCallback((reason?: SignInNotice) => {
    if (getToken() !== token) return
    clearResourceVisits()
    clearToken()
    queryClient.clear()
    setSignInNotice(reason)
    setTokenState(null)
    setUser(null)
  }, [queryClient, token])

  const logout = useCallback(async () => {
    try {
      await logoutApi()
      clearSession()
    } catch {
      // Local sign-out must still work during a network or storage outage.
      clearSession('logoutUnconfirmed')
    }
  }, [clearSession])

  const value = useMemo(() => {
    const roles = userRoles(user)
    return {
      token,
      user,
      isAuthenticated: Boolean(token && user),
      mustChangePassword: Boolean(user?.must_change_password),
      roles,
      isAdmin: isAdmin(user),
      canEdit: canEdit(user),
      isViewerOnly: isViewerOnly(user),
      canMutate: (resource: string) => canMutateResource(user, resource),
      canDelete: (resource: string) => canDeleteResource(user, resource),
      canExec: canExecPods(user),
      checkPermission: (resource: string, action: ResourceAction) =>
        checkResourcePermission(user, resource, action),
      applySession,
      signInNotice,
      clearSession,
      logout,
    }
  }, [token, user, signInNotice, applySession, clearSession, logout])

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

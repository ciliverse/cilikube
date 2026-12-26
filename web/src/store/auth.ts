import { createContext, useContext } from 'react'
import type { LoginResult, UserInfo } from '@/api/auth'
import type { ResourceAction } from '@/lib/permissions'

export type SignInNotice = 'passwordChanged' | 'logoutUnconfirmed'

type AuthContextValue = {
  token: string | null
  user: UserInfo | null
  isAuthenticated: boolean
  mustChangePassword: boolean
  roles: string[]
  isAdmin: boolean
  canEdit: boolean
  isViewerOnly: boolean
  canMutate: (resource: string) => boolean
  canDelete: (resource: string) => boolean
  canExec: boolean
  checkPermission: (resource: string, action: ResourceAction) => boolean
  applySession: (result: LoginResult) => void
  signInNotice?: SignInNotice
  clearSession: (reason?: SignInNotice) => void
  logout: () => Promise<void>
}

export const AuthContext = createContext<AuthContextValue | null>(null)

export function useAuth() {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within AuthProvider')
  return ctx
}

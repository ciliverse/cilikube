import { createContext, useContext } from 'react'
import type { EnvironmentItem } from '@/api/environment'

type EnvironmentContextValue = {
  environments: EnvironmentItem[]
  environmentId: string
  setEnvironmentId: (id: string) => void
  applyEnvironment: (env: EnvironmentItem) => void
  loading: boolean
  active?: EnvironmentItem
}

export const EnvironmentContext = createContext<EnvironmentContextValue | null>(null)

export function useEnvironment() {
  const ctx = useContext(EnvironmentContext)
  if (!ctx) throw new Error('useEnvironment must be used within EnvironmentProvider')
  return ctx
}

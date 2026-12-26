import { createContext, useContext } from 'react'

/** Empty string = all namespaces (cluster-wide list). */
export const ALL_NAMESPACES = ''

type NamespaceContextValue = {
  namespaces: string[]
  namespace: string
  setNamespace: (ns: string) => void
  loading: boolean
  isAllNamespaces: boolean
}

export const NamespaceContext = createContext<NamespaceContextValue | null>(null)

export function useNamespace() {
  const ctx = useContext(NamespaceContext)
  if (!ctx) throw new Error('useNamespace must be used within NamespaceProvider')
  return ctx
}

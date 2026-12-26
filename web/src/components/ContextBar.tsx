import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router-dom'
import { ClusterNamespaceControls } from '@/components/ClusterNamespaceControls'
import { contextScopeForPath, findNavItem, type NavGroup } from '@/nav/definitions'

export function ContextBar({ groups }: { groups: NavGroup[] }) {
  const { pathname, search } = useLocation()
  const { t } = useTranslation()
  const scope = contextScopeForPath(pathname)
  const item = findNavItem(pathname)
  const group = groups.find(g => g.items.some(i => i.to === item?.to))

  const alertSource = pathname === '/alerts' ? new URLSearchParams(search).get('source') : null
  if (alertSource === 'platform') return null
  if (!scope.cluster) return null

  return (
    <div className="app-context-bar">
      {group && item && (
        <div className="app-breadcrumb">
          <group.icon />
          <span>{t(group.titleKey)}</span>
          <ChevronRight />
          <span>{item.label || t(item.labelKey)}</span>
        </div>
      )}
      <ClusterNamespaceControls showNamespace={scope.namespace && alertSource !== 'alertmanager'} />
    </div>
  )
}

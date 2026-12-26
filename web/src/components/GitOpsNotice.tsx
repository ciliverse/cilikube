import { Link } from 'react-router-dom'
import { GitBranch } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { argoOwner } from '@/lib/insights'

export function GitOpsNotice({ object }: { object: unknown }) {
  const { t } = useTranslation()
  const app = argoOwner(object)
  if (!app) return null
  return <aside className="flex flex-wrap items-center gap-2 rounded-lg border border-warn/30 bg-warn/5 px-4 py-3 text-sm">
    <GitBranch size={16} className="shrink-0 text-warn" />
    <span className="min-w-0 break-words">{t('gitops.managed', { app })}</span>
    <Link className="text-cyan hover:underline" to={'/gitops?app=' + encodeURIComponent(app)}>{t('gitops.view')} →</Link>
  </aside>
}

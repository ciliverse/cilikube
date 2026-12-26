import { useTranslation } from 'react-i18next'
import type { KubernetesVersionsState } from '@/hooks/useKubernetesVersions'
import { cn } from '@/lib/utils'

/** Where the version list came from, or why the built-in list is shown, with a refresh link. */
export function VersionSourceNote({ versions, fallbackHint, hasReference = false }: { versions: KubernetesVersionsState; fallbackHint: string; hasReference?: boolean }) {
  const { t, i18n } = useTranslation()
  const { data, error, loading, refresh } = versions
  let text = ''
  let warn = false
  if (error) {
    text = !data && hasReference ? t('provision.versionsRequestFailed', { error }) : error
    warn = true
  } else if (loading && !data) {
    text = t(hasReference ? 'provision.versionsLoadingReference' : 'provision.versionsLoading')
  } else if (data && !data.live) {
    text = `${t('provision.versionsFallback', { source: data.source, error: data.error })} ${fallbackHint}`
    warn = true
  } else if (data) {
    text = t('provision.versionsLive', { source: data.source, time: new Date(data.fetched_at).toLocaleString(i18n.language) })
  }
  if (!text) return null
  return (
    <p className={cn('text-xs leading-relaxed', warn ? 'text-warn' : 'text-text-dim')}>
      {text}{' '}
      <button
        type="button"
        className="text-cyan underline-offset-2 hover:underline disabled:opacity-50"
        disabled={loading}
        onClick={() => void refresh()}
      >
        {t('provision.versionsRefresh')}
      </button>
    </p>
  )
}

import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button, PageHeader } from '@/components/ui'
import { PluginPanel } from '@/components/PluginPanel'
import { pluginTitle } from '@/lib/plugins'
import { usePlugins } from '@/lib/usePlugins'

export function PluginFramePage() {
  const { id = '' } = useParams()
  const { t, i18n } = useTranslation()
  const { items, isLoading, refetch } = usePlugins()
  const plugin = items.find(item => item.id === id)
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col gap-3">
      <PageHeader title={plugin ? pluginTitle(plugin, i18n.language) : t('nav.plugins')}
        subtitle={plugin ? [plugin.id, plugin.version].filter(Boolean).join(' · ') : undefined} />
      {isLoading ? <p role="status">{t('common.loading')}</p> : plugin ? <PluginPanel plugin={plugin} /> :
        <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-text-dim">
          {t('pluginAdmin.unavailable')}
          <Button variant="outline" onClick={() => void refetch()}>{t('common.refresh')}</Button>
        </div>}
    </div>
  )
}

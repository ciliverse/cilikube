import { useTranslation } from 'react-i18next'
import { Button } from './ui'

/** Show only the user's existing draft if the live target can no longer be verified. */
export function RetainedYaml({ draft, cancel }: { draft: string; cancel: () => void }) {
  const { t } = useTranslation()
  return <div className="space-y-2 p-4">
    <p className="text-sm text-warn">{t('resourceList.draftOnly')}</p>
    <textarea readOnly aria-label="YAML" value={draft} spellCheck={false}
      className="term-surface w-full rounded-lg p-3 font-mono text-xs" rows={10} />
    <div className="flex flex-wrap justify-end gap-2">
      <Button variant="outline" onClick={() => void navigator.clipboard.writeText(draft)}>{t('common.copy')}</Button>
      <Button variant="ghost" onClick={cancel}>{t('resourceList.cancelEdit')}</Button>
    </div>
  </div>
}

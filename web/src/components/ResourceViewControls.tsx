import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Columns3, LockKeyhole, RotateCcw, Star } from 'lucide-react'
import { ResourceDialog } from './ResourceDialog'
import { Button } from './ui'
import { favoriteLimit, favoriteOf } from '@/lib/resourceView'
import type { useResourcePreferences } from '@/hooks/useResourcePreferences'

type Preferences = ReturnType<typeof useResourcePreferences>
type Column = { key: string; label: string; locked: boolean; hint?: string }

export function ColumnSettings({ columns, prefs }: { columns: Column[]; prefs: Preferences }) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<string[]>()
  const close = () => setDraft(undefined)
  const hiddenCount = columns.filter(col => !col.locked && prefs.hidden.includes(col.key)).length
  return <>
    <Button variant="outline" type="button" aria-haspopup="dialog"
      className="h-9 gap-1.5 px-2.5 text-[13px]" title={t('resourceList.columns')}
      aria-label={t('resourceList.columns')} onClick={() => setDraft(prefs.hidden)}>
      <Columns3 size={15} />
      <span className="hidden sm:inline">{t('resourceList.columns')}</span>
      {hiddenCount > 0 && <span className="size-1.5 rounded-full bg-cyan" />}
    </Button>
    {draft && <ResourceDialog title={t('resourceList.columns')} onClose={close}>
      <div className="min-h-0 overflow-auto p-4">
        <p className="mb-3 text-xs leading-5 text-text-dim">{t('resourceList.columnHint')}</p>
        <div className="grid gap-x-2 gap-y-1 min-[410px]:grid-cols-2">
          {columns.map(({ key, label, locked, hint }) => {
            const selected = locked || !draft.includes(key)
            return <label key={key} title={hint} className={'flex min-h-10 items-center gap-2 rounded-lg px-2 text-sm ' +
              (locked ? 'text-text-dim' : 'cursor-pointer hover:bg-mist')}>
              <input type="checkbox" className="size-4 shrink-0 accent-cyan" checked={selected} disabled={locked}
                onChange={() => setDraft(selected ? [...draft, key] : draft.filter(k => k !== key))} />
              <span className="min-w-0 break-words">{label}</span>
              {locked && <LockKeyhole aria-hidden size={12} />}
            </label>
          })}
        </div>
        <p className="mt-3 border-t border-line pt-3 text-xs leading-5 text-text-dim">{t('resourceList.shortcuts')}</p>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-1 border-t border-line p-3">
        <Button type="button" variant="ghost" className="mr-auto h-9 gap-1.5 px-2 text-xs" onClick={() => setDraft([])}>
          <RotateCcw size={13} />{t('resourceList.resetColumns')}
        </Button>
        <Button type="button" variant="ghost" className="h-9 px-2 text-xs" onClick={close}>{t('common.cancel')}</Button>
        <Button type="button" className="h-9 px-3 text-xs" onClick={() => { prefs.setHidden(draft); close() }}>{t('common.apply')}</Button>
      </div>
    </ResourceDialog>}
  </>
}

export function FavoriteButton({ item, prefs }: { item: any; prefs: Preferences }) {
  const { t } = useTranslation()
  const fav = favoriteOf(item?.metadata)
  if (!fav) return null
  const selected = prefs.includes(fav)
  const blocked = !selected && prefs.full
  const name = [fav.namespace, item.metadata.name].filter(Boolean).join('/')
  const label = blocked ? t('resourceList.favoriteLimit', { limit: favoriteLimit })
    : t(selected ? 'resourceList.unfavorite' : 'resourceList.favorite', { name })
  return <button type="button" className="resource-star" title={label} aria-label={label}
    aria-pressed={selected} disabled={blocked} onClick={() => prefs.toggle(fav)}>
    <Star size={15} fill={selected ? 'currentColor' : 'none'} />
  </button>
}

export function FavoritesSummary({ prefs, scope, count }: { prefs: Preferences; scope: string; count: number }) {
  const { t } = useTranslation()
  const [confirm, setConfirm] = useState(false)
  const close = () => setConfirm(false)
  return <div className="mb-2 flex shrink-0 flex-wrap items-center justify-between gap-x-3 text-xs text-text-dim">
    <span role="status">{t('resourceList.favoriteCount', { count, saved: prefs.favorites.length })}</span>
    {prefs.favorites.length > 0 && <button className="min-h-8 hover:text-cyan" type="button"
      aria-haspopup="dialog" onClick={() => setConfirm(true)}>{t('resourceList.clearFavorites')}</button>}
    {confirm && <ResourceDialog title={t('resourceList.clearFavorites')} onClose={close}>
      <p className="overflow-auto p-4 text-sm leading-6 text-text">{t('resourceList.clearHint', { scope, count: prefs.favorites.length })}</p>
      <div className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-line p-3">
        <Button variant="outline" className="h-9 px-3" onClick={close}>{t('common.cancel')}</Button>
        <Button className="h-9 px-3" onClick={() => { close(); prefs.clear() }}>{t('common.confirm')}</Button>
      </div>
    </ResourceDialog>}
  </div>
}

import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ArrowDown, ArrowUp, Columns2, RectangleHorizontal, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { defaultLayout, type Layout, type Widget } from '@/lib/dashboard'
import { Button } from '@/components/ui'

export function DashboardEditor({ layout, onClose, onSave }: {
  layout: Layout; onClose: () => void; onSave: (next: Layout) => void
}) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState(layout)
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = dialog.current!
    el.showModal()
    return () => el.close()
  }, [])
  const toggle = (field: 'hidden' | 'half', id: Widget) => {
    const list = draft[field]
    setDraft({ ...draft, [field]: list.includes(id) ? list.filter(w => w !== id) : [...list, id] })
  }
  const move = (index: number, delta: number) => {
    const order = [...draft.order]
    order.splice(index + delta, 0, ...order.splice(index, 1))
    setDraft({ ...draft, order })
  }
  return createPortal(
    <dialog ref={dialog} onCancel={onClose} aria-labelledby="layout-title"
      className="m-auto max-h-[90dvh] w-[min(32rem,95vw)] max-w-none rounded-2xl border border-line bg-panel-solid text-text shadow-xl backdrop:bg-black/35">
      <div className="flex items-center justify-between px-4 pt-4 sm:px-6">
        <h2 id="layout-title" className="text-lg font-semibold">{t('overview.customize')}</h2>
        <button className="shell-icon" aria-label={t('common.close')} onClick={onClose}><X /></button>
      </div>
      <div className="space-y-4 px-4 py-4 sm:px-6">
        <p className="text-xs leading-relaxed text-text-dim">{t('overview.layoutHint')}</p>
        <div className="divide-y divide-line rounded-xl border border-line">
          {draft.order.map((id, i) => {
            const title = t('overview.' + id)
            const half = draft.half.includes(id)
            return (
              <div key={id} className="flex items-center gap-1 py-2 pr-1.5 pl-3">
                <label className="mr-auto flex min-w-0 cursor-pointer items-center gap-2 text-sm">
                  <input type="checkbox" className="accent-cyan" checked={!draft.hidden.includes(id)} onChange={() => toggle('hidden', id)} />
                  {title}
                </label>
                <button className="shell-icon" aria-label={title + ' · ' + t('overview.half')}
                  aria-pressed={half} title={t(half ? 'overview.half' : 'overview.full')} onClick={() => toggle('half', id)}>
                  {half ? <Columns2 className="text-cyan" /> : <RectangleHorizontal />}
                </button>
                <button className="shell-icon disabled:opacity-30" aria-label={title + ' · ' + t('overview.up')}
                  disabled={!i} onClick={() => move(i, -1)}><ArrowUp /></button>
                <button className="shell-icon disabled:opacity-30" aria-label={title + ' · ' + t('overview.down')}
                  disabled={i === draft.order.length - 1} onClick={() => move(i, 1)}><ArrowDown /></button>
              </div>
            )
          })}
        </div>
        <label className="flex items-center justify-between gap-2 text-sm">{t('overview.refresh')}
          <select className="hud-field w-auto!" value={draft.interval} onChange={e => setDraft({ ...draft, interval: Number(e.target.value) })}>
            {[0, 30, 60, 120].map(seconds => <option key={seconds} value={seconds}>
              {seconds ? t('overview.seconds', { seconds }) : t('overview.manual')}
            </option>)}
          </select>
        </label>
        {draft.hidden.length === draft.order.length && <p role="alert" className="text-xs text-warn">{t('overview.keepOne')}</p>}
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button className="mr-auto px-1" variant="ghost" onClick={() => setDraft(defaultLayout)}>{t('navCustomizer.reset')}</Button>
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button onClick={() => onSave(draft)} disabled={draft.hidden.length === draft.order.length}>{t('common.save')}</Button>
        </div>
      </div>
    </dialog>, document.body,
  )
}

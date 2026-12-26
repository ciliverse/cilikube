import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import { Button } from './ui'
import './resourceList.css'

export function ResourceDialog({ title, onClose, children, busy }: {
  title: string; onClose: () => void; children: ReactNode; busy?: boolean
}) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    dialog.querySelector<HTMLElement>('[data-initial-focus]')?.focus({ preventScroll: true })
    return () => dialog.close()
  }, [])
  return <dialog ref={ref} aria-labelledby={id} className="resource-dialog"
    onCancel={event => { event.preventDefault(); if (!busy) onClose() }}
    onClick={event => { if (!busy && event.target === event.currentTarget) onClose() }}>
    <section className="flex max-h-[90dvh] flex-col">
      <header className="flex shrink-0 items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2 id={id} className="font-semibold text-text">{title}</h2>
        <Button type="button" disabled={busy} variant="ghost" className="size-8 p-0" aria-label={t('common.close')} onClick={onClose}><X size={16} /></Button>
      </header>
      {children}
    </section>
  </dialog>
}

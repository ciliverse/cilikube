import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { DEFAULT_TOPBAR, type TopbarPrefs, type Destination } from '@/nav/topbar'
import { TopbarEditor } from './TopbarEditor'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ChevronUp, Eye, EyeOff, PanelLeft, PanelTop, RotateCcw, X } from 'lucide-react'
import { Button } from './ui'
import { EMPTY_NAV_PREFS, orderNavGroups, setNavPrefs, type NavPrefs } from '@/nav/prefs'
import type { NavGroup } from '@/nav/definitions'
import { cn } from '@/lib/utils'

function toggleIn(list: string[], id: string): string[] {
  return list.includes(id) ? list.filter((v) => v !== id) : [...list, id]
}

/** Move `id` one slot up or down within `ids`, returning the new order. */
function moveWithin(ids: string[], id: string, delta: number): string[] {
  const from = ids.indexOf(id)
  const to = from + delta
  if (from < 0 || to < 0 || to >= ids.length) return ids
  const next = [...ids]
  next.splice(to, 0, ...next.splice(from, 1))
  return next
}

function ReorderButtons({
  onUp,
  onDown,
  canUp,
  canDown,
  upLabel,
  downLabel,
}: {
  onUp: () => void
  onDown: () => void
  canUp: boolean
  canDown: boolean
  upLabel: string
  downLabel: string
}) {
  return (
    <>
      <button
        type="button"
        className="nav-customizer-icon"
        aria-label={upLabel}
        title={upLabel}
        disabled={!canUp}
        onClick={onUp}
      >
        <ChevronUp className="h-3.5 w-3.5" />
      </button>
      <button
        type="button"
        className="nav-customizer-icon"
        aria-label={downLabel}
        title={downLabel}
        disabled={!canDown}
        onClick={onDown}
      >
        <ChevronDown className="h-3.5 w-3.5" />
      </button>
    </>
  )
}

function VisibilityButton({
  hidden,
  label,
  onClick,
}: {
  hidden: boolean
  label: string
  onClick: () => void
}) {
  return (
    <button
      type="button"
      className={cn('nav-customizer-icon', hidden && 'is-off')}
      aria-label={label}
      aria-pressed={!hidden}
      title={label}
      onClick={onClick}
    >
      {hidden ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
    </button>
  )
}

export type NavPanel = 'topbar' | 'sidebar'

export function NavCustomizer({ initialPanel, onClose, authorized, prefs, bar, items, onPreview, onSave }: {
  initialPanel: NavPanel
  onClose: () => void
  authorized: NavGroup[]
  prefs: NavPrefs
  bar: TopbarPrefs
  items: Map<string, Destination>
  onPreview: (next: TopbarPrefs) => void
  onSave: () => void
}) {
  const { t } = useTranslation()
  const dialog = useRef<HTMLDialogElement>(null)
  const [panel, setPanel] = useState(initialPanel)
  const [sidebar, setSidebar] = useState<NavPrefs | null>(null)
  const top = panel === 'topbar'

  useEffect(() => {
    const el = dialog.current!
    el.showModal()
    return () => el.close()
  }, [])

  return createPortal(
    <dialog className="layout-dialog" data-height={bar.height} ref={dialog} aria-labelledby="layout-title" onCancel={onClose}
      onClick={e => { if (e.target === e.currentTarget) onClose() }}>
      <div className="layout-body">
        <header>
          <h2 id="layout-title">{t('navCustomizer.title')}</h2>
          <button type="button" className="shell-icon" aria-label={t('common.close')} onClick={onClose}><X /></button>
        </header>
        <div className="layout-tabs">
          <button type="button" aria-pressed={top} onClick={() => setPanel('topbar')}>
            <PanelTop size={16} />{t('topbar.title')}
          </button>
          <button type="button" aria-pressed={!top} onClick={() => setPanel('sidebar')}>
            <PanelLeft size={16} />{t('nav.sidebar')}
          </button>
          <span>{t(top ? 'topbar.preview' : 'navCustomizer.subtitle')}</span>
        </div>
        <div key={panel} className="layout-scroll">
          {top ? (
            <TopbarEditor prefs={bar} items={items} update={patch => onPreview({ ...bar, ...patch })} />
          ) : (
            <SidebarEditor authorized={authorized} prefs={sidebar ?? prefs}
              update={patch => setSidebar(prev => ({ ...(prev ?? prefs), ...patch }))} />
          )}
        </div>
        <footer>
          <button type="button" className="layout-reset" onClick={() => {
            if (top) onPreview(DEFAULT_TOPBAR)
            else setSidebar(EMPTY_NAV_PREFS)
          }}>
            <RotateCcw size={14} />{t('navCustomizer.reset')}
          </button>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" onClick={() => {
            if (sidebar) setNavPrefs(sidebar)
            onSave()
          }}>{t('common.save')}</Button>
        </footer>
      </div>
    </dialog>,
    document.body,
  )
}

function SidebarEditor({ authorized, prefs, update }: {
  authorized: NavGroup[]
  prefs: NavPrefs
  update: (patch: Partial<NavPrefs>) => void
}) {
  const { t } = useTranslation()
  const groups = orderNavGroups(authorized, prefs)
  const groupIds = groups.map((group) => group.titleKey)

  const moveGroup = (titleKey: string, delta: number) => {
    update({ groupOrder: moveWithin(groupIds, titleKey, delta) })
  }

  const moveItem = (group: NavGroup, to: string, delta: number) => {
    const ids = group.items.map((item) => item.to)
    update({
      itemOrder: { ...prefs.itemOrder, [group.titleKey]: moveWithin(ids, to, delta) },
    })
  }

  const onlyThisGroup = (titleKey: string) => {
    update({ hiddenGroups: groupIds.filter((id) => id !== titleKey) })
  }

  const showAll = () => update({ hiddenGroups: [], hiddenItems: [] })

  const hiddenCount = prefs.hiddenGroups.length + prefs.hiddenItems.length

  return (
    <div className="space-y-3 p-4 sm:px-5">
      <div className="flex items-center justify-between text-xs text-text-dim">
        {hiddenCount > 0
          ? t('navCustomizer.hiddenCount', { count: hiddenCount })
          : t('navCustomizer.noneHidden')}
        <Button variant="ghost" type="button" onClick={showAll}>{t('navCustomizer.showAll')}</Button>
      </div>
      {groups.map((group, groupIndex) => {
        const groupHidden = prefs.hiddenGroups.includes(group.titleKey)
        return (
          <div
            key={group.titleKey}
            className={cn(
              'rounded-xl border border-line bg-panel/40',
              groupHidden && 'opacity-55',
            )}
          >
            <div className="flex items-center gap-2 border-b border-line px-3 py-2">
              <group.icon className="h-4 w-4 shrink-0 text-cyan" />
              <span className="min-w-0 flex-1 truncate text-[13px] font-semibold text-text">
                {t(group.titleKey)}
              </span>
              <button
                type="button"
                className="shrink-0 rounded border border-line px-2 py-1 text-[11px] text-text-dim transition hover:border-cyan hover:text-cyan"
                onClick={() => onlyThisGroup(group.titleKey)}
              >
                {t('navCustomizer.onlyThis')}
              </button>
              <ReorderButtons
                canUp={groupIndex > 0}
                canDown={groupIndex < groups.length - 1}
                onUp={() => moveGroup(group.titleKey, -1)}
                onDown={() => moveGroup(group.titleKey, 1)}
                upLabel={t('navCustomizer.moveUp')}
                downLabel={t('navCustomizer.moveDown')}
              />
              <VisibilityButton
                hidden={groupHidden}
                label={groupHidden ? t('navCustomizer.show') : t('navCustomizer.hide')}
                onClick={() =>
                  update({ hiddenGroups: toggleIn(prefs.hiddenGroups, group.titleKey) })
                }
              />
            </div>
            <div className="divide-y divide-line/60">
              {group.items.map((item, itemIndex) => {
                const itemHidden = prefs.hiddenItems.includes(item.to)
                return (
                  <div
                    key={item.to}
                    className={cn(
                      'flex items-center gap-2 px-3 py-1.5',
                      itemHidden && 'opacity-55',
                    )}
                  >
                    <item.icon className="h-3.5 w-3.5 shrink-0 text-text-dim" />
                    <span className="min-w-0 flex-1 truncate text-[12px] text-text">
                      {item.label || t(item.labelKey)}
                    </span>
                    <ReorderButtons
                      canUp={itemIndex > 0}
                      canDown={itemIndex < group.items.length - 1}
                      onUp={() => moveItem(group, item.to, -1)}
                      onDown={() => moveItem(group, item.to, 1)}
                      upLabel={t('navCustomizer.moveUp')}
                      downLabel={t('navCustomizer.moveDown')}
                    />
                    <VisibilityButton
                      hidden={itemHidden}
                      label={itemHidden ? t('navCustomizer.show') : t('navCustomizer.hide')}
                      onClick={() =>
                        update({ hiddenItems: toggleIn(prefs.hiddenItems, item.to) })
                      }
                    />
                  </div>
                )
              })}
            </div>
          </div>
        )
      })}
    </div>
  )
}

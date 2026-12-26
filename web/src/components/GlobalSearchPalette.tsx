import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight, History, Pin, Search, X } from 'lucide-react'
import { useGlobalSearchHits } from '@/hooks/useGlobalSearchHits'
import { ALL_NAMESPACES } from '@/store/namespace'
import { useCluster } from '@/store/cluster'
import { findNavItem } from '@/nav/definitions'
import { pinnedItems, type Destination } from '@/nav/topbar'
import { Badge } from '@/components/ui'
import { cn } from '@/lib/utils'

function shortcutLabel() {
  if (typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform)) {
    return '⌘K'
  }
  return 'Ctrl+K'
}

function readRecent(key: string): string[] {
  try {
    const paths = JSON.parse(sessionStorage.getItem(key) || '[]')
    return Array.isArray(paths) ? paths.filter(path => typeof path === 'string').slice(0, 8) : []
  } catch {
    return []
  }
}

export function GlobalSearchPalette({ account, items, pins }: {
  account: string
  items: Map<string, Destination>
  pins: string[]
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const [highlight, setHighlight] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  const listId = useId()
  const navigate = useNavigate()
  const location = useLocation()
  const { activeCluster } = useCluster()
  const { hits, loading, partial, namespace } = useGlobalSearchHits(q, open)
  const recentKey = 'cilikube_recent:' + account
  const [recent, setRecent] = useState(() => readRecent(recentKey))
  // Remember menu routes only. Never store resource names, query strings or chat prompts.
  const path = location.pathname === '/' ? '/ai' : findNavItem(location.pathname)?.to ?? location.pathname
  const current = items.get(path)?.to
  useEffect(() => {
    if (current) setRecent(prev => [current, ...prev.filter(p => p !== current)].slice(0, 8))
  }, [current])
  useEffect(() => {
    try {
      sessionStorage.setItem(recentKey, JSON.stringify(recent))
    } catch {
      // Recent navigation is still available in memory.
    }
  }, [recent, recentKey])

  const needle = q.trim().toLowerCase()
  const label = (item: Destination) => item.label || t(item.labelKey)
  const groups = needle ? [{
    name: t('nav.pageMatches'),
    pages: [...items.values()].filter(item => label(item).toLowerCase().includes(needle) ||
      item.to.toLowerCase().includes(needle)),
  }] : [
    { name: t('nav.recentPages'), pages: pinnedItems(recent.filter(p => p !== current && !pins.includes(p)), items) },
    { name: t('topbar.pinned'), pages: pinnedItems(pins, items) },
  ]
  const pages = groups.flatMap(group => group.pages.map(item => ({ item, group: group.name })))
  const results = [...pages.map(({ item }) => item.to), ...hits.map(hit => hit.to)]
  const nsLabel =
    namespace === ALL_NAMESPACES || !namespace ? t('common.allNamespaces') : namespace

  const close = () => {
    setOpen(false)
    setQ('')
    setHighlight(0)
  }

  const go = (to: string) => {
    close()
    navigate(to, { state: { from: `${location.pathname}${location.search}` } })
  }

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (document.querySelector('dialog[open]')) return
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen(true)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  useEffect(() => {
    if (!open) return
    const t = window.setTimeout(() => inputRef.current?.focus(), 0)
    const onDoc = (e: MouseEvent) => {
      if (panelRef.current?.contains(e.target as Node)) return
      const trigger = document.getElementById('hud-global-search-trigger')
      if (trigger?.contains(e.target as Node)) return
      close()
    }
    const onEsc = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') close()
    }
    document.addEventListener('mousedown', onDoc)
    document.addEventListener('keydown', onEsc)
    return () => {
      window.clearTimeout(t)
      document.removeEventListener('mousedown', onDoc)
      document.removeEventListener('keydown', onEsc)
    }
  }, [open])

  useEffect(() => {
    setHighlight(0)
  }, [q, open])

  const selected = highlight < results.length ? highlight : 0
  useEffect(() => {
    if (open) document.getElementById(listId + '-' + selected)?.scrollIntoView({ block: 'nearest' })
  }, [selected, open, listId])

  const onListKey = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setHighlight(results.length ? (selected + 1) % results.length : 0)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setHighlight(results.length ? (selected - 1 + results.length) % results.length : 0)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (results[selected]) go(results[selected])
    }
  }

  const panel =
    open &&
    createPortal(
      <div className="hud-global-search-root fixed inset-0 flex items-stretch justify-center bg-black/35 p-0 backdrop-blur-[2px] sm:items-start sm:px-4 sm:pt-[12vh]">
        <div
          ref={panelRef}
          role="dialog"
          aria-modal="true"
          aria-label={t('nav.resourceSearch')}
          className="flex h-full w-full max-w-xl flex-col overflow-hidden rounded-none border-0 border-line bg-panel-solid shadow-none sm:h-auto sm:max-h-[min(70vh,36rem)] sm:rounded-2xl sm:border sm:shadow-[var(--menu-shadow)]"
        >
          <div className="flex items-center gap-2 border-b border-line px-3 py-3 pt-[max(0.75rem,env(safe-area-inset-top))] sm:py-2.5 sm:pt-2.5">
            <Search className="h-4 w-4 shrink-0 text-cyan" />
            <input
              ref={inputRef}
              className="hud-field min-w-0 flex-1 border-0 bg-transparent px-0 text-base shadow-none focus:ring-0 sm:text-[13px]"
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onKeyDown={onListKey}
              role="combobox"
              aria-expanded={open}
              aria-label={t('nav.resourceSearch')}
              aria-activedescendant={results.length ? listId + '-' + selected : undefined}
              placeholder={t('nav.searchPlaceholder')}
              aria-controls={listId}
              aria-autocomplete="list"
            />
            <button
              type="button"
              className="inline-flex h-9 w-9 items-center justify-center rounded border border-line text-text-dim sm:hidden"
              aria-label={t('common.close')}
              onClick={close}
            >
              <X className="h-4 w-4" />
            </button>
            <kbd className="hidden rounded border border-line px-1.5 py-0.5 font-mono text-[10px] text-text-dim sm:inline">
              Esc
            </kbd>
          </div>
          <div
            id={listId}
            role="listbox"
            className="min-h-0 flex-1 overflow-y-auto overscroll-contain py-1 sm:max-h-[50vh] sm:flex-none"
          >
            {pages.map(({ item, group }, index) => (
              <div key={item.to} role="presentation">
                {pages[index - 1]?.group !== group && (
                  <div className="flex items-center gap-2 px-4 pt-3 pb-1.5 text-xs text-text-dim">
                    {needle ? <ArrowUpRight size={14} /> : pins.includes(item.to) ? <Pin size={14} /> : <History size={14} />}
                    {group}
                  </div>
                )}
                <button type="button" role="option" id={listId + '-' + index} aria-selected={index === selected}
                  className={cn('flex w-full cursor-pointer items-center gap-3 px-5 py-2.5 text-left text-sm',
                    index === selected ? 'bg-cyan/10 text-cyan' : 'hover:bg-mist')}
                  onMouseMove={() => setHighlight(index)} onClick={() => go(item.to)}>
                  <item.icon size={16} className="shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{label(item)}</span>
                  <span className="max-w-[40%] truncate text-xs text-text-dim">
                    {item.group ? t(item.group) : t('nav.sections')}
                  </span>
                </button>
              </div>
            ))}
            {needle && !!hits.length && (
              <div className="px-4 pt-3 pb-1.5 text-xs text-text-dim">{t('nav.resourceMatches')}</div>
            )}
            {loading && <p className="px-4 py-2 text-xs text-text-dim">{t('common.loading')}</p>}
            {partial && <p role="status" className="px-4 py-2 text-xs text-warn">{t('nav.partialResults')}</p>}
            {needle && !loading && !partial && !results.length && (
              <p className="px-4 py-6 text-center text-xs text-text-dim">{t('nav.noResources')}</p>
            )}
            {!needle && !pages.length && <p className="p-5 text-center text-sm text-text-dim">{t('nav.searchPlaceholder')}</p>}
            {hits.map((h, idx) => (
              <button
                key={`${h.kind}-${h.namespace}-${h.name}`}
                type="button"
                role="option"
                id={listId + '-' + (idx + pages.length)}
                aria-selected={idx + pages.length === selected}
                className={cn(
                  'flex min-h-12 w-full items-center gap-3 px-4 py-3 text-left font-mono text-[13px] transition sm:min-h-0 sm:py-2 sm:text-[12px]',
                  idx + pages.length === selected ? 'bg-cyan/10 text-cyan' : 'text-text hover:bg-mist',
                )}
                onMouseMove={() => setHighlight(idx + pages.length)}
                onClick={() => go(h.to)}
              >
                <Badge tone="neutral">{h.kind}</Badge>
                <span className="min-w-0 flex-1 truncate font-semibold">{h.name}</span>
                <span className="max-w-[30%] shrink-0 truncate text-text-dim">
                  {h.namespace || 'cluster'}
                </span>
              </button>
            ))}
          </div>
          <div className="flex shrink-0 items-center gap-3 border-t border-line px-4 py-3 text-xs text-text-dim">
            <span className="min-w-0 flex-1 truncate">{activeCluster?.name || '—'} / {nsLabel}</span>
            {items.has('/search') && <button type="button" className="flex items-center gap-1 text-cyan hover:underline"
              onClick={() => go('/search?' + new URLSearchParams({ q: q.trim(), cluster: activeCluster?.id || '', namespace }))}>
              {t('searchPage.multi')}<ArrowUpRight size={13} />
            </button>}
            {!needle && !!recent.length && (
              <button type="button" className="cursor-pointer hover:text-cyan" onClick={() => {
                setRecent([])
                setHighlight(0)
                inputRef.current?.focus()
              }}>{t('nav.clearRecent')}</button>
            )}
          </div>
        </div>
      </div>,
      document.body,
    )

  return (
    <>
      <button
        id="hud-global-search-trigger"
        type="button"
        className="hud-select hud-select-trigger flex h-9 w-full min-w-0 max-w-full items-center justify-start gap-2 px-3 py-2 text-left text-text-dim"
        onClick={() => setOpen(true)}
        aria-label={t('nav.resourceSearch')}
      >
        <Search className="h-3.5 w-3.5 shrink-0 text-cyan/80" />
        <span className="min-w-0 flex-1 truncate text-[12px]">
          {t('nav.searchPlaceholder')}
        </span>
        <kbd className="hidden shrink-0 rounded border border-line px-1.5 py-0.5 font-mono text-[10px] text-text-dim sm:inline">
          {shortcutLabel()}
        </kbd>
      </button>
      {panel}
    </>
  )
}

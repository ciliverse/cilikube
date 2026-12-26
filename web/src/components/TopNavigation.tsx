import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ChevronDown, Maximize, Minimize, SlidersHorizontal } from 'lucide-react'
import { cn } from '@/lib/utils'
import { findNavItem, type NavSectionId } from '@/nav/definitions'
import { pinnedItems, type Destination, type TopbarPrefs } from '@/nav/topbar'

export function FullscreenToggle() {
  const { t } = useTranslation()
  const [active, setActive] = useState(!!document.fullscreenElement)
  useEffect(() => {
    const sync = () => setActive(!!document.fullscreenElement)
    document.addEventListener('fullscreenchange', sync)
    return () => document.removeEventListener('fullscreenchange', sync)
  }, [])
  if (!document.fullscreenEnabled) return null
  const label = t(active ? 'topbar.exitFullscreen' : 'topbar.fullscreen')
  return (
    <button type="button" className="shell-icon fullscreen-toggle" title={label} aria-label={label}
      onClick={async () => {
        try {
          if (document.fullscreenElement) await document.exitFullscreen()
          else await document.documentElement.requestFullscreen()
        } catch {
          window.alert(t('topbar.fullscreenFailed'))
        }
      }}
    >
      {active ? <Minimize /> : <Maximize />}
    </button>
  )
}

export function TopNavigation({ prefs, items, section, onCustomize }: {
  prefs: TopbarPrefs
  items: Map<string, Destination>
  section: NavSectionId
  onCustomize: () => void
}) {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const pins = pinnedItems(prefs.paths, items)
  const unpinnedSections = [...items.values()].filter(item => item.section && !prefs.paths.includes(item.to))
  const current = findNavItem(pathname)?.to ?? pathname
  const active = pins.find(item => item.to === current) ??
    [...items.values()].find(item => item.section === section)
  const label = (item: Destination) => item.label || t(item.labelKey)
  const container = useRef<HTMLDivElement>(null)
  const ruler = useRef<HTMLDivElement>(null)
  const more = useRef<HTMLButtonElement>(null)
  const [limit, setLimit] = useState(0)
  const [open, setOpen] = useState(false)
  const count = pins.length
  const needsMore = unpinnedSections.length > 0

  // Measure real translated labels, including font changes and icon-only mode.
  useLayoutEffect(() => {
    const region = container.current!
    const row = ruler.current!
    function fit() {
      const available = region.clientWidth
      const gap = parseFloat(getComputedStyle(row).columnGap) || 0
      const widths = Array.from(row.children, child => child.getBoundingClientRect().width)
      const extra = widths.pop() ?? 0
      // In icon mode the final link can be narrower than the More button.
      const total = widths.reduce((sum, width) => sum + width + gap, -gap)
      if (!needsMore && total <= available) {
        setLimit(widths.length)
        return
      }
      let used = 0
      let n = 0
      for (const width of widths) {
        const next = used + (n ? gap : 0) + width
        if (next + gap + extra > available) break
        n++
        used = next
      }
      setLimit(n)
    }
    fit()
    const observer = new ResizeObserver(fit)
    observer.observe(region)
    observer.observe(row)
    return () => observer.disconnect()
  }, [count, needsMore, prefs, active?.to, t])

  const rest = [...pins.slice(limit), ...unpinnedSections]
  const showMore = rest.length > 0
  useEffect(() => {
    setOpen(false)
  }, [pathname, showMore])

  useEffect(() => {
    if (!open) return
    const dismiss = (e: Event) => {
      if (!container.current?.contains(e.target as Node)) setOpen(false)
    }
    const escape = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        more.current?.focus()
      }
    }
    document.addEventListener('pointerdown', dismiss)
    document.addEventListener('focusin', dismiss)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', dismiss)
      document.removeEventListener('focusin', dismiss)
      document.removeEventListener('keydown', escape)
    }
  }, [open])

  function content(item: Destination) {
    return <><item.icon aria-hidden /><span>{label(item)}</span></>
  }

  const moreContent = <><span>{t('topbar.more')}</span><ChevronDown aria-hidden /></>
  const moreActive = active && rest.includes(active)
  return (
    <div className="app-topbar-center" ref={container}>
      <div className="topbar-measure" aria-hidden>
        <div className="app-topbar-switch" ref={ruler}>
          {pins.map(item => (
            <span className={cn('app-topbar-switch-item', item === active && 'is-active')} key={item.to}>
              {content(item)}
            </span>
          ))}
          <span className={cn('app-topbar-switch-item topbar-more', moreActive && 'is-active')}>{moreContent}</span>
        </div>
      </div>
      <nav className="app-topbar-switch" aria-label={t('nav.sections')}>
        {pins.slice(0, limit).map(item => (
          <Link key={item.to} to={item.to} aria-label={label(item)} title={label(item)}
            className={cn('app-topbar-switch-item', item === active && 'is-active')}
            aria-current={item === active ? 'page' : undefined}
            onClick={() => setOpen(false)}
          >
            {content(item)}
          </Link>
        ))}
        {showMore && (
          <div className="topbar-overflow">
            <button ref={more} type="button" aria-expanded={open} onClick={() => setOpen(!open)}
              className={cn('app-topbar-switch-item topbar-more', moreActive && 'is-active')}
            >
              {moreContent}
            </button>
            {open && (
              <div className="topbar-dropdown">
                {rest.map(item => (
                  <Link key={item.to} to={item.to} aria-current={item === active ? 'page' : undefined}
                    onClick={() => setOpen(false)}>
                    {content(item)}
                  </Link>
                ))}
                <button type="button" onClick={() => { setOpen(false); onCustomize() }}>
                  <SlidersHorizontal />{t('navCustomizer.title')}
                </button>
              </div>
            )}
          </div>
        )}
      </nav>
    </div>
  )
}

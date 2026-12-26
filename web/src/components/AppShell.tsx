import { Link, NavLink, Outlet, useLocation } from 'react-router-dom'
import { AnimatePresence, motion } from 'framer-motion'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import {
  ChevronDown, ListFilter, Menu, Moon, PanelLeftClose, PanelLeftOpen, Pin, SlidersHorizontal, Sun, X,
} from 'lucide-react'
import { useStoredFlag } from '@/hooks/useStoredFlag'
import { shouldSkipEnterAnim } from '@/lib/motionPrefs'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { contextScopeForPath, pathInGroup, type NavGroup } from '@/nav/definitions'
import { useNavModel } from '@/nav/useNavModel'
import { useTheme } from '@/theme/useTheme'
import { DEFAULT_THEME_ID } from '@/theme/themes'
import { switchTheme } from '@/theme/switchTheme'
import { APP_VERSION, formatAppVersion } from '@/lib/version'
import { NavCustomizer, type NavPanel } from './NavCustomizer'
import { destinations, useTopbarPrefs, type TopbarPrefs } from '@/nav/topbar'
import { FullscreenToggle, TopNavigation } from './TopNavigation'
import { BrandMark } from './BrandMark'
import { ContextBar } from './ContextBar'
import { GlobalSearchPalette } from './GlobalSearchPalette'
import { OAuthAccountBanner } from './OAuthAccountBanner'
import { AiDock } from './AiDock'
import { StarSupportFloat } from './StarSupportCta'
import { AboutDialog } from './AboutDialog'
import { UserMenu } from './UserMenu'
import { cn } from '@/lib/utils'

function ThemeToggle() {
  const { t } = useTranslation()
  const { theme } = useTheme()
  const last = useRef({ light: DEFAULT_THEME_ID, dark: 'carbon' })
  const dark = theme.mode === 'dark'
  const label = t(dark ? 'nav.lightMode' : 'nav.darkMode')
  return (
    <button type="button" className="shell-icon theme-toggle" aria-label={label} title={label}
      onClick={() => {
        last.current[theme.mode] = theme.id
        switchTheme(last.current[dark ? 'light' : 'dark'])
      }}
    >
      {dark ? <Sun /> : <Moon />}
    </button>
  )
}

function NavBody({
  groups,
  pinned,
  onTogglePin,
  onAbout,
  onCustomize,
  onNavigate,
}: {
  groups: NavGroup[]
  pinned: string[]
  onTogglePin: (path: string) => void
  onAbout: () => void
  onCustomize: () => void
  onNavigate?: () => void
}) {
  const { t } = useTranslation()
  const location = useLocation()
  const activeGroupKey =
    groups.find((group) => pathInGroup(location.pathname, group))?.titleKey ?? null

  const [openByKey, setOpenByKey] = useState<Record<string, boolean>>(() => {
    const initial: Record<string, boolean> = {}
    for (const group of groups) {
      initial[group.titleKey] = pathInGroup(location.pathname, group)
    }
    return initial
  })

  useEffect(() => {
    if (!activeGroupKey) return
    setOpenByKey((prev) =>
      prev[activeGroupKey] ? prev : { ...prev, [activeGroupKey]: true },
    )
  }, [activeGroupKey, location.pathname])

  const [filter, setFilter] = useState('')
  const query = filter.trim().toLowerCase()
  const input = useRef<HTMLInputElement>(null)
  const nav = useRef<HTMLElement>(null)
  const matches = query ? groups.map(group => ({
    ...group,
    items: t(group.titleKey).toLowerCase().includes(query) ? group.items :
      group.items.filter(item => [item.label || t(item.labelKey), item.to]
        .some(text => text?.toLowerCase().includes(query))),
  })).filter(group => group.items.length) : groups

  useEffect(() => {
    if (query) nav.current?.scrollTo(0, 0)
    else {
      const frame = requestAnimationFrame(() => {
        nav.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' })
      })
      return () => cancelAnimationFrame(frame)
    }
  }, [location.pathname, query, activeGroupKey])

  return (
    <>
      <div className="app-nav-filter">
        <ListFilter aria-hidden />
        <input
          ref={input}
          aria-label={t('nav.filter')}
          placeholder={t('nav.filter')}
          value={filter}
          onChange={event => setFilter(event.target.value)}
          onKeyDown={event => {
            if (event.key === 'Escape' && filter) {
              event.stopPropagation()
              setFilter('')
            }
            if (event.key === 'Enter' && query && !event.nativeEvent.isComposing) {
              nav.current?.querySelector('a')?.click()
            }
          }}
        />
        {filter && (
          <button type="button" aria-label={t('nav.clearFilter')} onClick={() => {
            setFilter('')
            input.current?.focus()
          }}><X /></button>
        )}
      </div>
      <nav ref={nav} className="app-nav" aria-label={t('nav.sidebar')}>
        {matches.length === 0 && <p className="p-3 text-sm text-text-dim">{t('nav.noMatches')}</p>}
        {matches.map(group => {
          const open = Boolean(query || openByKey[group.titleKey])
          return (
            <div key={group.titleKey} className={cn('app-nav-section', group.titleKey === activeGroupKey && 'is-current')}>
              <button
                type="button"
                className="app-nav-toggle"
                aria-expanded={open}
                disabled={Boolean(query)}
                onClick={() => setOpenByKey(prev => ({ ...prev, [group.titleKey]: !open }))}
              >
                <group.icon className="app-nav-icon" />
                <span className="app-nav-label">{t(group.titleKey)}</span>
                {!query && <ChevronDown className="app-nav-chevron" />}
              </button>
              {open && (
                <div className="app-nav-list">
                  {group.items.map(item => {
                    const label = item.label || t(item.labelKey)
                    const fixed = pinned.includes(item.to)
                    const action = t(fixed ? 'topbar.remove' : 'topbar.add')
                    return (
                      <div key={item.to} className="nav-entry">
                        <NavLink
                          to={item.to}
                          end={item.to === '/' || item.exact}
                          onClick={() => {
                            setOpenByKey(prev => ({ ...prev, [group.titleKey]: true }))
                            setFilter('')
                            onNavigate?.()
                          }}
                          className={({ isActive }) => cn('app-nav-item', isActive && 'is-active')}
                        >
                          <span className="app-nav-label" title={label}>{label}</span>
                        </NavLink>
                        <button
                          type="button"
                          className="nav-pin"
                          title={action}
                          aria-label={action + ' ' + label}
                          aria-pressed={fixed}
                          onClick={() => onTogglePin(item.to)}
                        >
                          <Pin size={14} fill={fixed ? 'currentColor' : 'none'} />
                        </button>
                      </div>
                    )
                  })}
                </div>
              )}
            </div>
          )
        })}
      </nav>
      <div className="app-sidebar-footer">
        <button type="button" onClick={onCustomize}>
          <SlidersHorizontal />
          {t('topbar.sidebarSettings')}
        </button>
        <button type="button" className="sidebar-version" title={t('about.title')}
          aria-label={t('about.title') + ' ' + formatAppVersion(APP_VERSION)} onClick={onAbout}>
          {formatAppVersion(APP_VERSION)}
        </button>
      </div>
    </>
  )
}

export function AppShell() {
  const { t } = useTranslation()
  const { user, roles, isViewerOnly } = useAuth()
  const location = useLocation()
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const scope = contextScopeForPath(location.pathname)
  // Discard drafts and confirmation dialogs when their target changes.
  const targetKey = JSON.stringify([scope.cluster && clusterId, scope.namespace && namespace])
  const [about, setAbout] = useState(false)
  const [mobileNavOpen, setMobileNavOpen] = useState(false)
  const account = String(user?.id ?? user?.username)
  const { prefs: savedBar, save: saveBar } = useTopbarPrefs(account)
  const [customize, setCustomize] = useState<NavPanel | null>(null)
  const [preview, setPreview] = useState<TopbarPrefs | null>(null)
  const bar = preview ?? savedBar
  const editTopbar = () => setCustomize('topbar')
  const closeEditor = () => {
    setCustomize(null)
    setPreview(null)
  }
  const [collapsed, setCollapsed] = useStoredFlag('cilikube_sidebar_collapsed', false)
  const collapseLabel = t(collapsed ? 'nav.expand' : 'nav.collapse')
  const aiHomeRef = useRef(false)
  const [aiDockOpen, setAiDockOpen] = useState(() => {
    try {
      return localStorage.getItem('cilikube_ai_dock') === '1'
    } catch {
      return false
    }
  })

  useEffect(() => {
    setMobileNavOpen(false)
  }, [location.pathname])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (aiHomeRef.current || document.querySelector('dialog[open]')) return
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'j') {
        e.preventDefault()
        setAiDockOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  useEffect(() => {
    if (!mobileNavOpen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMobileNavOpen(false)
    }
    const desktop = window.matchMedia('(min-width: 768px)')
    const closeOnDesktop = () => {
      if (desktop.matches) setMobileNavOpen(false)
    }
    desktop.addEventListener('change', closeOnDesktop)
    window.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      desktop.removeEventListener('change', closeOnDesktop)
      document.body.style.overflow = prev
    }
  }, [mobileNavOpen])

  const aiHome = location.pathname === '/ai' || location.pathname === '/'
  aiHomeRef.current = aiHome
  const section = aiHome
    ? 'ai'
    : location.pathname.startsWith('/marketplace')
      ? 'marketplace'
      : 'console'

  const { visible: visibleGroups, authorized: authorizedGroups, prefs: navPrefs } =
    useNavModel(section)

  const items = destinations(authorizedGroups)
  const persistBar = (next: TopbarPrefs) => {
    if (!saveBar(next)) window.alert(t('topbar.storageFailed'))
  }
  const sidebarProps = {
    groups: visibleGroups,
    pinned: savedBar.paths,
    onAbout: () => {
      setMobileNavOpen(false)
      setAbout(true)
    },
    onTogglePin: (path: string) => {
      if (!items.has(path)) return
      const paths = savedBar.paths.includes(path)
        ? savedBar.paths.filter(p => p !== path)
        : [...savedBar.paths, path]
      persistBar({ ...savedBar, paths })
    },
  }

  const primaryRole = roles.includes('admin')
    ? 'admin'
    : roles.includes('editor')
      ? 'editor'
      : roles.includes('viewer')
        ? 'viewer'
        : user?.role || 'user'

  const skipEnterAnim = shouldSkipEnterAnim()

  return (
    <div inert={mobileNavOpen} className="app-shell relative flex h-dvh w-full flex-col overflow-hidden pb-[env(safe-area-inset-bottom)] pt-[env(safe-area-inset-top)]">
      <header className="app-topbar" data-look={bar.style} data-height={bar.height}
        data-labels={bar.labels} data-align={bar.align}>
        <div className="app-topbar-left">
          {!aiHome && (
            <button
              type="button"
              className="shell-icon app-topbar-nav-toggle"
              aria-label={t(mobileNavOpen ? 'nav.collapse' : 'nav.expand')}
              aria-expanded={mobileNavOpen}
              onClick={() => setMobileNavOpen(!mobileNavOpen)}
            >
              {mobileNavOpen ? <X /> : <Menu />}
            </button>
          )}
          <Link to="/ai" className="shell-brand" aria-label="CiliKube">
            <img src="/favicon.svg" width="32" height="32" alt="" />
            <BrandMark showVersion={false} />
          </Link>
          {!aiHome && (
            <button
              type="button"
              className="shell-icon app-sidebar-toggle"
              title={collapseLabel}
              aria-label={collapseLabel}
              aria-expanded={!collapsed}
              onClick={() => setCollapsed(!collapsed)}
            >
              {collapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
            </button>
          )}
        </div>

        <TopNavigation items={items} prefs={bar} section={section} onCustomize={editTopbar} />

        <div className="app-topbar-right">
          <div className="app-topbar-search" hidden={!bar.tools.includes('search')}>
            <GlobalSearchPalette key={account} account={account} items={items} pins={savedBar.paths} />
          </div>
          {bar.tools.includes('theme') && <ThemeToggle />}
          {bar.tools.includes('fullscreen') && <FullscreenToggle />}
          {bar.tools.includes('customize') && (
            <button type="button" className="shell-icon layout-trigger"
              aria-label={t('navCustomizer.title')} title={t('navCustomizer.title')} onClick={editTopbar}>
              <SlidersHorizontal />
            </button>
          )}
          <UserMenu
            primaryRole={primaryRole}
            onAbout={sidebarProps.onAbout}
            isViewerOnly={isViewerOnly}
            onCustomize={editTopbar}
          />
        </div>
      </header>

      {about && <AboutDialog onClose={() => setAbout(false)} />}
      {customize && (
        <NavCustomizer
          initialPanel={customize}
          onClose={closeEditor}
          authorized={authorizedGroups}
          prefs={navPrefs}
          bar={bar}
          items={items}
          onPreview={setPreview}
          onSave={() => {
            if (preview) persistBar(preview)
            closeEditor()
          }}
        />
      )}

      {/* Mobile drawer — portal to body so topbar (z-shell) cannot bury it */}
      {typeof document !== 'undefined'
        ? createPortal(
            <AnimatePresence>
              {!aiHome && mobileNavOpen ? (
                <>
                  <motion.button
                    type="button"
                    key="nav-backdrop"
                    className="fixed inset-0 z-[var(--z-drawer-backdrop)] bg-black/35 md:hidden"
                    aria-label={t('nav.collapse')}
                    initial={{ opacity: 0 }}
                    animate={{ opacity: 1 }}
                    exit={{ opacity: 0 }}
                    transition={{ duration: 0.18 }}
                    onClick={() => setMobileNavOpen(false)}
                  />
                  <motion.aside
                    key="nav-drawer"
                    className="fixed inset-y-0 left-0 z-[var(--z-drawer)] flex w-[min(86vw,300px)] flex-col border-r border-line bg-panel-solid pt-[env(safe-area-inset-top)] shadow-[var(--menu-shadow)] md:hidden"
                    initial={{ x: '-100%' }}
                    animate={{ x: 0 }}
                    exit={{ x: '-100%' }}
                    transition={{ type: 'tween', duration: 0.22, ease: 'easeOut' }}
                  >
                    <div className="flex h-14 shrink-0 items-center justify-between border-b border-line px-3">
                      <div className="shell-brand"><img src="/favicon.svg" width="28" alt="" /><BrandMark showVersion={false} /></div>
                      <button
                        type="button"
                        className="shell-icon"
                        aria-label={t('nav.collapse')}
                        onClick={() => setMobileNavOpen(false)}
                      >
                        <X className="h-5 w-5" />
                      </button>
                    </div>

                    <NavBody {...sidebarProps} onNavigate={() => setMobileNavOpen(false)}
                      onCustomize={() => {
                        setMobileNavOpen(false)
                        setCustomize('sidebar')
                      }}
                    />
                  </motion.aside>
                </>
              ) : null}
            </AnimatePresence>,
            document.body,
          )
        : null}

      <div className="relative flex min-h-0 w-full flex-1">
        {/* AI home uses the chat history rail in place of the console navigation */}
        {!aiHome ? (
          <aside className={cn('app-sidebar', collapsed && 'is-collapsed')}>
            <NavBody {...sidebarProps} onCustomize={() => setCustomize('sidebar')} />
          </aside>
        ) : null}

        <main
          className={cn(
            'relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden',
            aiHome
              ? 'px-0 py-0'
              : 'app-workspace',
          )}
        >
          {/* Cluster/namespace scope for this page — the AI page carries its own */}
          {!aiHome ? <ContextBar groups={visibleGroups} /> : null}

          {!aiHome ? (
            <div className="shrink-0">
              <OAuthAccountBanner />
            </div>
          ) : null}

          <motion.div
            key={location.pathname}
            className={cn(
              'flex h-full min-h-0 w-full min-w-0 flex-1 flex-col',
              aiHome ? 'overflow-hidden' : 'overflow-y-auto overscroll-contain',
            )}
            initial={skipEnterAnim ? false : { opacity: 0, y: 6 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: skipEnterAnim ? 0 : 0.2, ease: 'easeOut' }}
          >
            <Outlet key={targetKey} />
          </motion.div>
        </main>
      </div>
      {!aiHome ? <AiDock key={JSON.stringify([account, clusterId, namespace])} open={aiDockOpen} onOpenChange={setAiDockOpen} /> : null}
      <StarSupportFloat />
    </div>
  )
}

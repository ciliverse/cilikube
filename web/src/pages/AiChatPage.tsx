import { useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'framer-motion'
import {
  Activity,
  Boxes,
  History,
  Loader2,
  MessageSquarePlus,
  PanelLeftClose,
  Search,
  Terminal,
  X,
  Zap,
} from 'lucide-react'
import { getAiStatus, streamAiChat, type AiChatMessage, type AiResourceRef } from '@/api/ai'
import { AiComposer } from '@/components/AiComposer'
import { AiSessionRow } from '@/components/AiSessionRow'
import { aiSessionStore, displayChatTitle, groupAiSessions, type AiSession } from '@/lib/aiSessions'
import { resourceEvidenceLink, validInvestigation, validTarget, type InvestigationTarget } from '@/lib/aiEvidence'
import { AiEvidence } from '@/components/AiEvidence'
import { AiScopePicker } from '@/components/AiScopePicker'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { useAiAccess } from '@/hooks/useAiAccess'
import { useAuth } from '@/store/auth'
import {
  allAiSkills,
  deleteCustomSkill,
  upsertCustomSkill,
  type AiSkillDef,
} from '@/lib/aiSkills'
import { getFleetSummary } from '@/api/cluster'
import {
  buildFleetFocusPrompt,
  buildFleetInspectPrompt,
  buildFleetTourStepPrompt,
  buildFleetTourDraft,
  buildInvestigatePrompt,
  fleetIssueScore,
  parseFleetFocus,
  parseFleetInspectSearch,
  parseFleetTourSearch,
  parseInvestigateSearch,
  resourceRefLabel,
} from '@/lib/aiInvestigate'
import { useStoredFlag } from '@/hooks/useStoredFlag'
import { shouldSkipEnterAnim } from '@/lib/motionPrefs'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { cn } from '@/lib/utils'

function useIsDesktopHistory() {
  const [desktop, setDesktop] = useState(() =>
    typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)').matches : true,
  )
  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1024px)')
    const onChange = () => setDesktop(mq.matches)
    onChange()
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])
  return desktop
}

export function AiChatPage() {
  const { user } = useAuth()
  const { clusterId, clusterError } = useCluster()
  const { access, authorized, allowed, pending } = useAiAccess()
  const { t } = useTranslation()
  if (pending) return <p className="p-6">{t('common.loading')}</p>
  if (!user || !authorized) return <div className="mx-auto flex h-full max-w-xl flex-col items-center justify-center gap-4 p-5">
    <Activity size={24} className="text-cyan"/>
    <h2 className="text-lg font-semibold">{t('ai.investigateLabel')}</h2>
    <ResourceQueryNotice query={access} />
    {!access.isError && <p className="text-center text-sm text-text-dim">
      {t(clusterError ? 'resourceList.failed' : clusterId ? 'investigation.fullAccess' : 'topology.pickCluster')}
    </p>}
    <AiScopePicker />
    <Link to="/fleet" className="text-sm text-cyan hover:underline">{t('nav.fleet')}</Link>
  </div>
  const account = JSON.stringify([user.id, user.username])
  return <ScopedChat key={JSON.stringify([account, clusterId, [...allowed].sort()])} account={account} allowed={allowed}/>
}

function ScopedChat({ account, allowed }: { account: string; allowed: string[] }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const emptyTitle = t('ai.newChat')
  const { clusterId, activeCluster, switching } = useCluster()
  const { token } = useAuth()
  const store = aiSessionStore(account, clusterId, allowed)
  const { namespace, setNamespace } = useNamespace()
  const navigate = useNavigate()
  const location = useLocation()
  const skipMotion = shouldSkipEnterAnim()
  const statusQ = useQuery({
    queryKey: ['ai-status'],
    queryFn: getAiStatus,
    refetchInterval: 30_000,
  })

  const [sessions, setSessions] = useState<AiSession[]>(() => store.listAiSessions())
  const [activeId, setActiveId] = useState(sessions[0]?.id || '')
  const [messages, setMessages] = useState<AiChatMessage[]>(sessions[0]?.messages || [])
  const [input, setInput] = useState('')
  const [prepared, setPrepared] = useState<{
    prompt: string; title: string; investigation?: InvestigationTarget
  }>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [skills, setSkills] = useState<AiSkillDef[]>(() => allAiSkills(account, lang))

  useEffect(() => {
    setSkills(allAiSkills(account, lang))
  }, [lang, account])
  const isDesktop = useIsDesktopHistory()
  const [railOpen, setRailOpen] = useStoredFlag('cilikube_ai_rail', true)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const historyOpen = isDesktop ? railOpen : drawerOpen
  const setHistoryOpen = (open: boolean) => {
    if (isDesktop) setRailOpen(open)
    else setDrawerOpen(open)
  }
  const closeHistory = () => setHistoryOpen(false)

  useEffect(() => {
    if (isDesktop) setDrawerOpen(false)
    if (!drawerOpen) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setDrawerOpen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [drawerOpen, isDesktop])

  const bottomRef = useRef<HTMLDivElement>(null)
  const abortRef = useRef<AbortController | null>(null)
  const ready = Boolean(statusQ.data?.ready && !switching)
  const isEmpty = messages.length === 0

  useEffect(() => () => {
    abortRef.current?.abort()
    abortRef.current = null
  }, [])

  useEffect(() => {
    if (messages.at(-1)?.investigation) {
      // Start at the conclusion, even if a long report fills several screens.
      bottomRef.current?.previousElementSibling?.scrollIntoView({ block: 'start' })
    } else {
      bottomRef.current?.scrollIntoView({ behavior: skipMotion ? 'auto' : 'smooth' })
    }
  }, [messages, busy, skipMotion])

  const evidence = useMemo(() => mergeRefs([], messages.flatMap(messageResources)), [messages])
  const refreshSessions = () => setSessions(store.listAiSessions())

  const stop = () => {
    abortRef.current?.abort()
    abortRef.current = null
    setBusy(false)
    setMessages(current => current.map(m => m.tools?.some(tool => tool.ok === undefined)
      ? { ...m, tools: m.tools.filter(tool => tool.ok !== undefined) } : m))
  }

  const hydrateSession = (session?: AiSession) => {
    stop()
    setActiveId(session?.id || '')
    setMessages(session?.messages || [])
    setErr('')
    setInput('')
    setPrepared(undefined)
    if (!isDesktop) closeHistory()
    refreshSessions()
  }

  const startNew = () => hydrateSession()

  const selectSession = (id: string) => {
    if (id !== activeId) hydrateSession(store.getAiSession(id))
  }

  const sessionGroups = useMemo(
    () =>
      groupAiSessions(sessions, {
        today: t('ai.groupToday'),
        yesterday: t('ai.groupYesterday'),
        week: t('ai.groupWeek'),
        month: t('ai.groupMonth'),
        older: t('ai.groupOlder'),
      }),
    [sessions, t],
  )

  const removeSession = (id: string) => {
    const label = displayChatTitle(store.getAiSession(id)?.title, t('ai.thisChat'))
    if (!window.confirm(t('ai.deleteChatConfirm', { title: label }))) return
    store.deleteAiSession(id)
    if (id === activeId) hydrateSession(store.listAiSessions()[0])
    else refreshSessions()
  }

  const renameSession = (id: string, title: string) => {
    store.renameAiSession(id, title)
    refreshSessions()
  }

  const duplicateSession = (id: string) => {
    const copy = store.duplicateAiSession(id, { emptyTitle, copySuffix: t('ai.copySuffix') })
    if (copy) hydrateSession(copy)
  }

  const clearAllSessions = () => {
    if (!sessions.length || !window.confirm(t('ai.clearAllConfirm', { count: sessions.length }))) return
    store.clearAiSessions()
    startNew()
  }

  type Request = {
    question: string
    namespace: string
    investigation?: InvestigationTarget
    clusterId: string
    clusterName?: string
    skillId?: string
  }

  async function runTurn(request: Request, previous: AiChatMessage[], ac: AbortController) {
    const history = [...previous, { role: 'user' as const, content: request.question, clusterId: request.clusterId }]
    let answer: AiChatMessage = {
      role: 'assistant', content: '', tools: [], resources: [], clusterId: request.clusterId,
      clusterName: request.clusterName, namespace: request.namespace, at: new Date().toISOString(),
    }
    const patch = (part: Partial<AiChatMessage>) => {
      if (ac.signal.aborted) return
      answer = { ...answer, ...part }
      setMessages([...history, answer])
    }
    patch({})
    await streamAiChat(
      history.filter(m => m.clusterId === request.clusterId && m.content).map(m => ({ role: m.role, content: m.content })),
      { clusterId: request.clusterId, token, namespace: request.namespace, investigate: request.investigation,
        skillId: request.skillId, language: lang, signal: ac.signal },
      {
        onToolCall: name => patch({ tools: [...(answer.tools || []), { name }] }),
        onToolResult: (name, ok) => {
          const tools = [...(answer.tools || [])]
          const i = tools.map(tool => tool.name).lastIndexOf(name)
          if (i >= 0) tools[i] = { name, ok }
          else tools.push({ name, ok })
          patch({ tools })
        },
        onResources: items => patch({ resources: mergeRefs(answer.resources || [], items) }),
        onInvestigation: investigation => patch({ investigation }),
        onMessage: content => patch({ content }),
        onError: message => patch({ content: t('ai.errorPrefix', { message }) }),
      },
    )
    if (!answer.content && !ac.signal.aborted) patch({ content: t('ai.requestFailed') })
    return [...history, answer]
  }

  const send = async (
    text: string, skillId?: string,
    options?: { title: string; namespace: string; investigation?: InvestigationTarget; tour?: boolean },
  ) => {
    const question = text.trim()
    if (!question && !options?.tour) return
    if (abortRef.current) return setErr(t('ai.stopBeforeSend'))
    if (!ready) return setErr(statusQ.isError ? t('ai.connectFailed') : t('ai.unavailable'))
    const ac = new AbortController()
    abortRef.current = ac
    setBusy(true)
    setErr('')
    setInput('')
    setPrepared(undefined)
    let session = options ? undefined : store.getAiSession(activeId)
    const persist = (next: AiChatMessage[]) => {
      if (ac.signal.aborted) return
      if (!session) {
        session = store.createAiSession({ clusterName: activeCluster?.name })
        if (options?.title) session = { ...session, title: options.title, titleCustom: true }
      } else {
        // A different tab may have renamed or deleted this conversation.
        const fresh = store.getAiSession(session.id)
        if (!fresh) return
        session = fresh
      }
      store.saveAiSession({ ...session, messages: next })
      setActiveId(session.id)
      setMessages(next)
      refreshSessions()
    }

    try {
      if (!options?.tour) {
        persist(await runTurn({
          question, namespace: options?.namespace ?? namespace, clusterId, clusterName: activeCluster?.name,
          skillId, investigation: options?.investigation,
        }, options ? [] : messages, ac))
        return
      }

      // A fleet tour never changes the selected cluster. Each turn carries
      // only its own cluster context. Build the aggregate locally.
      const summary = await getFleetSummary(ac.signal)
      if (ac.signal.aborted) return
      const targets = (summary.clusters || []).filter(c => c.reachable && allowed.includes(c.id))
        .sort((a, b) => fleetIssueScore(b) - fleetIssueScore(a)).slice(0, 8)
      if (!targets.length) return setErr(t('ai.noReachableClusters'))
      options.title = t('ai.fleetHealth', { count: targets.length })
      let base: AiChatMessage[] = []
      for (const [i, c] of targets.entries()) {
        base = await runTurn({
          question: buildFleetTourStepPrompt(c.name, i + 1, targets.length, lang),
          clusterId: c.id, clusterName: c.name, namespace: '',
        }, base, ac)
        if (ac.signal.aborted) return
        persist(base)
      }
      const count = (n?: number, truncated?: boolean) => n == null ? '—' : (truncated ? '≥ ' : '') + n
      const lines = targets.map(c => t('investigation.fleetRow', {
        name: c.name, pods: count(c.unhealthy_pods, c.pods_truncated), events: count(c.warning_events, c.events_truncated),
      }))
      persist([...base, { role: 'assistant', content: [t('investigation.fleetSummary'), ...lines].join('\n') }])
    } catch (e) {
      if (!ac.signal.aborted) setErr(e instanceof Error ? e.message : t('ai.requestFailed'))
    } finally {
      if (abortRef.current === ac) {
        abortRef.current = null
        setBusy(false)
      }
    }
  }

  const openRequest = useEffectEvent(() => {
    const params = new URLSearchParams(location.search)
    const tour = parseFleetTourSearch(params)
    const fleet = parseFleetInspectSearch(params)
    const target = parseInvestigateSearch(params)
    const forwarded = location.state?.aiQuestion
    const draft = typeof forwarded === 'string' ? forwarded : params.get('q')
    if (!target && !fleet && !tour && draft === null) return
    navigate('/ai', { replace: true })
    startNew()
    if (!target && !fleet && !tour) {
      setInput(draft || '')
      return
    }
    let title = ''
    let prompt = ''
    let investigation: InvestigationTarget | undefined
    let auto = params.get('auto') === '1'
    if (tour) {
      prompt = buildFleetTourDraft(lang)
    } else if (fleet) {
      if (fleet.clusterId !== clusterId) return setErr(t('searchPage.missing'))
      const focus = parseFleetFocus(params)
      const display = activeCluster?.name || clusterId
      prompt = focus ? buildFleetFocusPrompt(display, focus, lang) : buildFleetInspectPrompt(display, lang)
      title = t('ai.inspectLabel') + ' · ' + display
    } else if (target) {
      if (target.kind === 'Pod' || target.kind === 'Deployment') {
        investigation = { kind: target.kind, name: target.name, namespace: target.namespace || '', uid: target.uid }
        if (!validTarget(investigation)) return setErr(t('searchPage.missing'))
      }
      // Only pinned, structured targets can trigger automatic resource reads.
      auto = auto && target.clusterId === clusterId && !!investigation?.uid
      prompt = buildInvestigatePrompt(target, lang)
      title = t('ai.investigateLabel') + ' · ' + resourceRefLabel(target)
      if (target.namespace) setNamespace(target.namespace)
    }
    if (auto && ready) {
      void send(prompt, undefined, { title, namespace: target?.namespace || '', investigation, tour: !!tour })
    } else {
      setInput(prompt)
      if (target) {
        const pinned = target.clusterId === clusterId && investigation?.uid ? investigation : undefined
        setPrepared({ prompt, title, investigation: pinned })
      }
      if (!ready) setErr(statusQ.isError ? t('ai.connectFailed') : t('ai.unavailable'))
    }
  })

  useEffect(() => {
    if (statusQ.isLoading || switching) return
    // Cancel an abandoned navigation before opening an SSE connection.
    let cancelled = false
    queueMicrotask(() => { if (!cancelled) openRequest() })
    return () => { cancelled = true }
  }, [location.key, statusQ.isLoading, switching])
  const startSkills = useMemo(() => skills.filter((s) => s.group === 'combo').slice(0, 3), [skills])
  const pinned = prepared && prepared.prompt === input && prepared.investigation?.namespace === namespace
    ? prepared.investigation : undefined
  const composerHint = prepared && input
    ? t(pinned ? 'investigation.pinned' : 'investigation.plainDraft')
    : statusQ.data?.provider?.toLowerCase() === 'openai' && ready ? t('investigation.providerHint') : undefined

  const composer = (
    <AiComposer
      value={input}
      hint={composerHint}
      onChange={setInput}
      onSend={(text, skillId) => {
        const question = typeof text === 'string' ? text : input
        const structured = !skillId && pinned && prepared && question === prepared.prompt
          ? { title: prepared.title, namespace, investigation: pinned } : undefined
        void send(question, skillId, structured)
      }}
      onStop={stop}
      busy={busy}
      ready={ready}
      err={err}
      evidence={evidence}
      skills={skills}
      landing={isEmpty}
      onSaveCustomSkill={(input) => {
        const saved = upsertCustomSkill(account, input, lang)
        if (saved) setSkills(allAiSkills(account, lang))
        return saved
      }}
      onDeleteCustomSkill={(id) => {
        if (deleteCustomSkill(account, id)) setSkills(allAiSkills(account, lang))
      }}
    />
  )

  const historyRail = (
    <div className="ai-ops-rail">
      <div className="ai-ops-rail-head">
        <div className="ai-ops-rail-title">{t('ai.chats')}</div>
        <button
          type="button"
          className="shell-icon"
          onClick={closeHistory}
          title={t('ai.closeHistory')}
          aria-label={t('ai.closeHistory')}
        >
          {isDesktop ? <PanelLeftClose /> : <X />}
        </button>
      </div>

      <p className="mx-3 mb-3 text-[11px] leading-relaxed text-text-dim">{t('investigation.scopeHint')}</p>
      <button type="button" className="ai-ops-new" onClick={startNew}>
        <MessageSquarePlus className="h-4 w-4" />
        {t('ai.newChat')}
      </button>

      <div className="ai-ops-session-list">
        {sessions.length === 0 ? (
          <p className="ai-ops-rail-empty">{t('ai.historyEmpty')}</p>
        ) : (
          <div className="ai-ops-timeline">
            {sessionGroups.map((group) => (
              <div key={group.key} className="ai-ops-session-group">
                <div className="ai-ops-session-group-label">{group.label}</div>
                {group.sessions.map((s) => (
                  <AiSessionRow
                    key={s.id}
                    session={s}
                    active={s.id === activeId}
                    onSelect={() => selectSession(s.id)}
                    onRename={(title) => renameSession(s.id, title)}
                    onDuplicate={() => duplicateSession(s.id)}
                    onDelete={() => removeSession(s.id)}
                  />
                ))}
              </div>
            ))}
          </div>
        )}
      </div>

      {sessions.length > 0 ? (
        <button type="button" className="ai-ops-clear-all" onClick={clearAllSessions}>
          {t('ai.clearHistory')}
        </button>
      ) : null}
    </div>
  )

  return (
    <div className={cn('ai-ops', isEmpty && 'is-landing', historyOpen && 'rail-open')}>
      <aside
        className={cn('ai-ops-aside', historyOpen ? 'is-open' : 'is-closed')}
        inert={!historyOpen || !isDesktop}
      >
        {isDesktop && historyRail}
      </aside>

      <AnimatePresence>
        {historyOpen && !isDesktop ? (
          <>
            <motion.button
              type="button"
              className="ai-ops-backdrop"
              aria-label={t('ai.closeHistory')}
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              onClick={closeHistory}
            />
            <motion.aside
              className="ai-ops-drawer"
              initial={{ x: '-100%' }}
              animate={{ x: 0 }}
              exit={{ x: '-100%' }}
              transition={{ type: 'tween', duration: 0.2 }}
            >
              {historyRail}
            </motion.aside>
          </>
        ) : null}
      </AnimatePresence>

      <section className="ai-ops-stage">
        {(!historyOpen || !isDesktop) && (
          <div className="ai-ops-toolbar">
            <button
              type="button"
              className="shell-icon ai-ops-history-btn"
              onClick={() => setHistoryOpen(true)}
              aria-label={t('ai.openHistory')}
              title={t('ai.openHistory')}
              aria-expanded={historyOpen}
            >
              <History />
            </button>
          </div>
        )}

        {!ready && !statusQ.isLoading ? (
          <div className="ai-ops-banner">{t('ai.unavailable')}</div>
        ) : null}

        {isEmpty ? (
          <div className="ai-ops-empty">
            <div className="ai-ops-empty-core">
              <img src="/favicon.svg" alt="" className="ai-ops-mark" />
              <h2 className="ai-ops-hero-title">{t('ai.heroTitle')}</h2>
              <p className="ai-ops-start-lead">{t('ai.heroSub')}</p>
              <div className="ai-ops-start-list">
                {startSkills.map((s) => (
                  <button
                    key={s.id}
                    type="button"
                    className="ai-ops-start-item"
                    disabled={busy || !ready}
                    onClick={() => {
                      void send(s.prompt, s.id)
                    }}
                  >
                    <span className="ai-ops-start-icon" aria-hidden>
                      {s.id === 'skill_inspect_combo' ? (
                        <Activity className="h-4 w-4" />
                      ) : s.id === 'skill_triage_combo' ? (
                        <Search className="h-4 w-4" />
                      ) : (
                        <Boxes className="h-4 w-4" />
                      )}
                    </span>
                    <span className="ai-ops-start-copy">
                      <span className="ai-ops-start-label">{s.label}</span>
                      <span className="ai-ops-start-blurb">{s.blurb}</span>
                    </span>
                  </button>
                ))}
              </div>
              {composer}
            </div>
          </div>
        ) : (
          <>
            <div className="ai-ops-messages">
              <div className="ai-ops-messages-inner">
                {messages.map((m, i) => (
                  <MessageBlock
                    key={`${activeId}-${i}`}
                    message={m}
                    pending={busy && i === messages.length - 1 && m.role === 'assistant' && !m.content}
                  />
                ))}
                <div ref={bottomRef} />
              </div>
            </div>
            <div className="ai-ops-dock">{composer}</div>
          </>
        )}
      </section>
    </div>
  )
}

function MessageBlock({ message, pending }: { message: AiChatMessage; pending?: boolean }) {
  const { t } = useTranslation()
  const user = message.role === 'user'
  const resources = messageResources(message)
  const report = message.investigation
  const verified = report && validInvestigation(report, message.clusterId || '')
  return (
    <div className={cn('ai-ops-msg', user ? 'is-user' : 'is-bot')}>
      <div className={cn('ai-ops-bubble', verified && 'w-full')}>
        {!user && !verified && message.clusterId ? (
          <div className="mb-2 break-all text-xs text-text-dim">
            {message.clusterName || message.clusterId}
            {message.namespace && ' / ' + message.namespace}
            {message.at && ' · ' + new Date(message.at).toLocaleString()}
          </div>
        ) : null}
        {message.tools?.length ? (
          <div className="ai-ops-tools">
            {message.tools.map((tool, ti) => (
              <div key={ti} className="ai-ops-tool">
                {tool.ok === undefined ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <span className={tool.ok ? 'ok' : 'err'}>{tool.ok ? 'OK' : 'ERR'}</span>
                )}
                <code>{tool.name}</code>
              </div>
            ))}
          </div>
        ) : null}
        {verified ? <AiEvidence report={report} clusterName={message.clusterName} content={message.content} pending={pending}/>
          : <div className="ai-ops-text">
            {message.content || (pending ? <span className="ai-ops-typing">{t('ai.typing')}</span> : '')}
          </div>}
        {resources.length ? (
          <div className="ai-ops-cards">
            {resources.map((r) => (
              <ResourceCard key={r.href + (r.console || '')} refItem={r} />
            ))}
          </div>
        ) : null}
      </div>
    </div>
  )
}

function messageResources(message: AiChatMessage): AiResourceRef[] {
  if (!message.clusterId || !Array.isArray(message.resources)) return []
  return message.resources.flatMap(r => {
    const href = resourceEvidenceLink(r, message.clusterId || '')
    return href ? [{ ...r, href }] : []
  })
}

function ResourceCard({ refItem }: { refItem: AiResourceRef }) {
  const isConsole = Boolean(refItem.console)
  return (
    <Link to={refItem.href} className="ai-ops-card" title={refItem.label || refItem.name}>
      {isConsole ? <Terminal className="h-3.5 w-3.5 shrink-0" /> : <Zap className="h-3.5 w-3.5 shrink-0" />}
      <span className="truncate">{refItem.label || refItem.name}</span>
    </Link>
  )
}

function mergeRefs(a: AiResourceRef[], b: AiResourceRef[]): AiResourceRef[] {
  const seen = new Set(a.map((r) => r.href + (r.console || '')))
  const out = [...a]
  for (const r of b) {
    const k = r.href + (r.console || '')
    if (!r.href || seen.has(k)) continue
    seen.add(k)
    out.push(r)
  }
  return out
}

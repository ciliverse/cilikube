import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ExternalLink, Sparkles, Square, X } from 'lucide-react'
import { getAiStatus, streamAiChat, type AiChatMessage } from '@/api/ai'
import { useAuth } from '@/store/auth'
import { useAiAccess } from '@/hooks/useAiAccess'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { cn } from '@/lib/utils'

const OPEN_KEY = 'cilikube_ai_dock'

type Turn = { q: string; a: string; tools: string[] }

/**
 * Floating agent on console pages. It stays over the page and carries the
 * current cluster, namespace and route. The full conversation still lives on /ai.
 */
export function AiDock({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, i18n } = useTranslation()
  const location = useLocation()
  const { clusterId, activeCluster } = useCluster()
  const { namespace } = useNamespace()
  const { token } = useAuth()
  const { authorized, pending } = useAiAccess(open)
  const statusQ = useQuery({ queryKey: ['ai-status'], queryFn: getAiStatus, staleTime: 30_000 })
  const ready = authorized && Boolean(statusQ.data?.ready)
  const [draft, setDraft] = useState('')
  const [turns, setTurns] = useState<Turn[]>([])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const abortRef = useRef<AbortController | null>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    try {
      localStorage.setItem(OPEN_KEY, open ? '1' : '0')
    } catch {
      /* ignore */
    }
  }, [open])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onOpenChange(false)
    }
    window.addEventListener('keydown', onKey)
    const id = window.setTimeout(() => inputRef.current?.focus(), 40)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.clearTimeout(id)
    }
  }, [open, onOpenChange])

  useEffect(() => {
    const el = listRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [turns, busy])

  useEffect(() => () => abortRef.current?.abort(), [])
  useEffect(() => {
    if (authorized) return
    abortRef.current?.abort()
    setTurns([])
    setDraft('')
    setErr('')
  }, [authorized])

  const clusterLabel = activeCluster?.name || clusterId || t('ai.dockNoCluster')
  const nsLabel = namespace || t('ai.dockAllNamespaces')

  const ask = async (text: string) => {
    const q = text.trim()
    if (!q || busy || !ready) return
    setErr('')
    setDraft('')
    setTurns((prev) => [...prev, { q, a: '', tools: [] }])
    setBusy(true)
    const history: AiChatMessage[] = turns.flatMap((turn) => [
      { role: 'user' as const, content: turn.q },
      { role: 'assistant' as const, content: turn.a },
    ])
    const situated = [
      t('ai.dockContext', {
        page: location.pathname,
        cluster: clusterLabel,
        namespace: nsLabel,
      }),
      q,
    ].join('\n')
    const ac = new AbortController()
    abortRef.current = ac
    try {
      await streamAiChat(
        [...history, { role: 'user', content: situated }].map((m) => ({ role: m.role, content: m.content })),
        { clusterId, token, namespace, language: i18n.language, signal: ac.signal },
        {
          onToolCall: (name) => {
            setTurns((prev) => {
              const next = [...prev]
              const last = next[next.length - 1]
              if (last && !last.tools.includes(name)) next[next.length - 1] = { ...last, tools: [...last.tools, name] }
              return next
            })
          },
          onMessage: (content) => {
            setTurns((prev) => {
              const next = [...prev]
              const last = next[next.length - 1]
              if (last) next[next.length - 1] = { ...last, a: content }
              return next
            })
          },
          onError: (message) => setErr(message),
        },
      )
    } catch (e) {
      if (!ac.signal.aborted) setErr(e instanceof Error ? e.message : t('ai.requestFailed'))
    } finally {
      abortRef.current = null
      setBusy(false)
    }
  }

  const stop = () => abortRef.current?.abort()

  const path = location.pathname
  const suggestions = path.startsWith('/provision')
    ? [t('ai.dockSuggestProvision'), t('ai.dockSuggestVersion')]
    : path.startsWith('/pods') || path.startsWith('/fleet') || path.startsWith('/overview')
      ? [t('ai.dockSuggestHealth'), t('ai.dockSuggestPods')]
      : [t('ai.dockSuggestPage'), t('ai.dockSuggestHealth')]

  return (
    <div className="ai-dock">
      {open ? (
        <section className="ai-dock-panel" role="dialog" aria-label={t('ai.dockTitle')}>
          <header className="ai-dock-head">
            <div className="min-w-0">
              <div className="flex items-center gap-1.5 text-sm font-semibold text-text">
                <Sparkles className="h-3.5 w-3.5 text-cyan" />
                {t('ai.dockTitle')}
                <span className={cn('text-[11px] font-normal', ready ? 'text-ok' : 'text-text-dim')}>
                  {ready ? t('ai.online') : t('ai.offline')}
                </span>
              </div>
              <p className="truncate text-[11px] text-text-dim" title={`${clusterLabel} · ${nsLabel}`}>
                {clusterLabel} · {nsLabel}
              </p>
            </div>
            <button type="button" className="ai-dock-icon" aria-label={t('ai.dockClose')} onClick={() => onOpenChange(false)}>
              <X className="h-4 w-4" />
            </button>
          </header>
          <div ref={listRef} className="ai-dock-body">
            {!authorized ? (
              <p className="text-xs text-text-dim">{t(pending ? 'common.loading' : clusterId ? 'investigation.fullAccess' : 'topology.pickCluster')}</p>
            ) : turns.length === 0 ? (
              <div className="space-y-2">
                <p className="text-xs leading-relaxed text-text-dim">{t('ai.dockEmpty')}</p>
                <div className="flex flex-wrap gap-1.5">
                  {suggestions.map((s) => (
                    <button key={s} type="button" className="ai-dock-chip" disabled={busy} onClick={() => void ask(s)}>
                      {s}
                    </button>
                  ))}
                </div>
              </div>
            ) : (
              turns.map((turn, i) => (
                <div key={i} className="space-y-1.5">
                  <p className="text-xs font-medium text-text">{turn.q}</p>
                  {turn.tools.length ? (
                    <p className="text-[11px] text-text-dim">{t('ai.dockTools', { tools: turn.tools.join(', ') })}</p>
                  ) : null}
                  <p className="whitespace-pre-wrap text-xs leading-relaxed text-text-dim">
                    {turn.a || (busy && i === turns.length - 1 ? t('ai.typing') : '')}
                  </p>
                </div>
              ))
            )}
            {err ? <p className="text-xs text-danger">{err}</p> : null}
          </div>
          <form
            className="ai-dock-form"
            onSubmit={(e) => {
              e.preventDefault()
              void ask(draft)
            }}
          >
            {ready && statusQ.data?.provider?.toLowerCase() === 'openai' &&
              <p className="text-xs leading-relaxed text-text-dim">{t('investigation.providerHint')}</p>}
            <textarea
              ref={inputRef}
              className="ai-dock-input"
              rows={2}
              value={draft}
              placeholder={ready ? t('ai.dockPlaceholder') : t('ai.placeholderOffline')}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault()
                  void ask(draft)
                }
              }}
            />
            <div className="flex items-center justify-between gap-2">
              <Link
                to={clusterId ? '/ai?targetCluster=' + encodeURIComponent(clusterId) : '/ai'}
                state={{ aiQuestion: draft.trim() || turns.at(-1)?.q || '' }}
                className="inline-flex items-center gap-1 text-[11px] text-cyan hover:underline"
                onClick={() => onOpenChange(false)}
              >
                <ExternalLink className="h-3 w-3" />
                {t('ai.dockOpenFull')}
              </Link>
              {busy ? (
                <button type="button" className="ai-dock-send" onClick={stop}>
                  <Square className="h-3 w-3" />
                  {t('ai.stop')}
                </button>
              ) : (
                <button type="submit" className="ai-dock-send" disabled={!ready || !draft.trim()}>
                  {t('ai.dockSend')}
                </button>
              )}
            </div>
          </form>
        </section>
      ) : null}
      <button
        type="button"
        className={cn('ai-dock-fab', open && 'is-open')}
        aria-expanded={open}
        onClick={() => onOpenChange(!open)}
      >
        <Sparkles className="h-4 w-4" />
        <span>{open ? t('ai.dockClose') : t('ai.dockOpen')}</span>
      </button>
    </div>
  )
}

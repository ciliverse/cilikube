import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ArrowUpRight, ChartNoAxesColumn, Clock3, GitBranch, History, ListChecks } from 'lucide-react'
import { findingLink, reviewBaseline, type Finding, type Investigation } from '@/lib/aiEvidence'
import { useAuth } from '@/store/auth'

const tones = {
  ok: 'text-ok', warning: 'text-warn', partial: 'text-warn',
  unavailable: 'text-danger', changed: 'text-danger', empty: 'text-text-dim',
}

function Observation({ finding: f, clusterId, id }: { finding: Finding; clusterId: string; id: string }) {
  const { t, i18n } = useTranslation()
  const time = (when: string) => new Date(when).toLocaleTimeString(i18n.language, { hour12: false })
  const href = findingLink(f, clusterId)
  const link = f.state !== 'changed' && f.state !== 'unavailable' && !!f.target.uid
  const target = f.target.kind + ' ' + f.target.namespace + '/' + f.target.name
  return <li id={id} tabIndex={-1}
    className="grid min-w-0 scroll-my-3 grid-cols-[auto_minmax(0,1fr)] gap-x-2.5 py-3 focus:rounded-md focus:bg-cyan/5 focus:outline-2 focus:outline-offset-2 focus:outline-cyan">
    <span className="mt-0.5 h-fit rounded border border-line bg-mist px-1.5 py-0.5 font-mono text-[11px] font-medium text-text-dim">{f.id}</span>
    <div className="min-w-0 space-y-1">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
        <span className="font-semibold">{t('investigation.source.' + f.source)}</span>
        <span className={tones[f.state]}>{t('investigation.state.' + f.state)}</span>
        {f.incomplete && f.state === 'warning' && <span className="rounded border border-line px-1.5 py-0.5 text-[11px] text-text-dim">{t('investigation.state.partial')}</span>}
        <span className="inline-flex items-center gap-1 text-[11px] tabular-nums text-text-dim sm:ml-auto" title={f.at}>
          <Clock3 size={11} aria-hidden />
          {f.from && time(f.from) + ' – '}<time dateTime={f.at}>{time(f.at)}</time>
        </span>
      </div>
      <p className="break-words text-[13px] leading-5">{f.summary}</p>
      {link ? <Link to={href} title={f.target.uid} className="inline-flex max-w-full items-center gap-1 break-all text-xs text-cyan hover:underline"
        aria-label={t('investigation.open', { source: t('investigation.source.' + f.source), target })}>
        {target}<ArrowUpRight size={13} className="shrink-0" aria-hidden />
      </Link> : <span className="block break-all text-xs text-text-dim">{target}</span>}
    </div>
  </li>
}

export function AiEvidence({ report, clusterName, content, pending }: {
  report: Investigation; clusterName?: string; content: string; pending?: boolean
}) {
  const prefix = useId()
  const { t, i18n } = useTranslation()
  const { canMutate, isAdmin } = useAuth()
  const baseline = reviewBaseline(report)
  const first = report.findings[0]
  const at = new Date(first.at).toLocaleString(i18n.language, { hour12: false })
  const id = report.clusterId
  const git = report.gitOps
  const app = git && git !== '*' ? git : ''
  const citations = content.split(/(\[E[1-6]\])/g).map((part, index) => {
    if (index % 2 === 0) return part
    const f = report.findings.find(f => f.id === part.slice(1, -1))
    if (!f) return part
    const row = prefix + '-' + f.id
    const source = t('investigation.source.' + f.source)
    return <button key={index} type="button" aria-controls={row}
      aria-label={t('investigation.jump', { id: f.id, source })} title={source}
      className="inline-flex min-h-7 items-center rounded-md border border-cyan/25 bg-cyan/5 px-1.5 align-middle font-mono text-xs font-medium text-cyan hover:bg-cyan/15 focus-visible:outline-2 focus-visible:outline-cyan"
      onClick={() => {
        const item = document.getElementById(row)
        item?.focus({ preventScroll: true })
        item?.scrollIntoView({ block: 'center' })
      }}>{f.id}</button>
  })
  return <>
    <div className="ai-ops-text">
      {content ? citations : pending ? <span className="ai-ops-typing">{t('ai.typing')}</span> : null}
    </div>
    <section aria-label={t('investigation.title')} className="mt-3 w-full min-w-0 rounded-xl border border-line bg-panel px-3 sm:px-4">
      <header className="flex flex-wrap items-start justify-between gap-2 border-b border-line py-3">
        <div className="min-w-0">
          <h3 className="flex items-center gap-2 text-sm font-semibold"><ListChecks size={16} className="text-cyan"/>{t('investigation.title')}</h3>
          <p className="mt-1 break-all text-xs text-text-dim" title={id}>{clusterName || id} · {at}</p>
        </div>
        <span className="inline-flex items-center gap-1 rounded-md bg-cyan/10 px-2 py-1 text-[11px] text-cyan"><ChartNoAxesColumn size={12}/>{t('investigation.readOnly')}</span>
      </header>
      <ol className="divide-y divide-line">{report.findings.map(f => <Observation key={f.id} id={prefix + '-' + f.id} finding={f} clusterId={id} />)}</ol>
      <details className="border-t border-line py-2 text-xs text-text-dim">
        <summary className="cursor-pointer leading-5">{t('investigation.scope')}</summary>
        <p className="mt-1 break-all font-mono">{id} · UID {report.target.uid || '—'} · RV {report.version || '—'}</p>
        <p className="mt-1 leading-5">{t('investigation.sampleHint')}</p>
        {isAdmin && report.version && report.target.uid && <Link
          className="mt-1 inline-flex items-center gap-1 font-medium text-cyan hover:underline"
          to={'/audit?' + new URLSearchParams({ cluster_id: id, namespace: report.target.namespace, object_uid: report.target.uid })}>
          {t('delivery.audit')}<ArrowUpRight size={13} aria-hidden/>
        </Link>}
      </details>
      {git ? <div className="border-t border-line py-3 text-xs">
        <Link className="inline-flex items-center gap-1 break-all font-medium text-cyan hover:underline"
          to={'/gitops?' + new URLSearchParams({ app, targetCluster: id })}>
          <GitBranch size={14}/>{t('gitops.view')} {app}
        </Link>
      </div> : baseline ? <div className="space-y-2 border-t border-line py-3">
        <p className="text-xs leading-5 text-text-dim">{t('investigation.compareHint')}</p>
        <Link to={findingLink(first, id, true)} state={{ aiReview: baseline }}
          className="inline-flex items-center gap-1.5 rounded-lg border border-cyan/30 bg-cyan/10 px-3 py-2 text-xs font-semibold text-cyan hover:bg-cyan/15">
          <History size={14}/>{t(canMutate('deployments') ? 'investigation.review' : 'release.history')}<ArrowUpRight size={13}/>
        </Link>
      </div> : null}
    </section>
  </>
}

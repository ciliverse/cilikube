import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useQuery } from '@tanstack/react-query'
import { Check, CircleAlert, Copy, ExternalLink, RefreshCw, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { apiGet } from '@/lib/api'
import { APP_REPO_URL, formatAppVersion } from '@/lib/version'
import { Button } from './ui'

type ServerVersion = {
  version: string
  build_time?: string
  git_commit?: string
  go_version?: string
  platform?: string
  arch?: string
}

export function AboutDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDialogElement>(null)
  const [copy, setCopy] = useState<'idle' | 'done' | 'manual'>('idle')
  const version = useQuery({
    queryKey: ['server-version'],
    queryFn: async () => {
      const data = await apiGet<ServerVersion>('/api/v1/system/version')
      if (typeof data?.version !== 'string' || !data.version.trim()) throw new Error('Missing server version')
      return data
    },
    retry: false,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  useEffect(() => {
    const el = ref.current!
    el.showModal()
    return () => el.close()
  }, [])

  const info = version.isError ? undefined : version.data
  const frontend = formatAppVersion()
  const backend = info && formatAppVersion(info.version)
  const mismatch = backend && frontend !== backend
  const rows = [
    [t('about.frontend'), frontend],
    [t('about.backend'), backend],
    [t('about.platform'), [info?.platform, info?.arch].filter(Boolean).join(' / ')],
    ['Go', info?.go_version],
    [t('about.commit'), info?.git_commit],
    [t('about.built'), info?.build_time],
  ].map(([name, value]) => [name, value && value !== 'unknown' ? value : '—'])
  const details = ['CiliKube', ...rows.map(row => row.join('  '))].join('\n')

  return createPortal(
    <dialog ref={ref} aria-labelledby="about-title" onCancel={onClose}
      onClick={event => { if (event.target === event.currentTarget) onClose() }}
      className="m-auto w-[min(30rem,94vw)] max-w-none rounded-2xl border border-line bg-panel-solid text-text shadow-xl backdrop:bg-black/35">
      <div className="p-5 sm:p-6">
        <div className="flex items-center gap-3">
          <img src="/favicon.svg" alt="" width="40" height="40" />
          <div>
            <h2 id="about-title" className="text-lg font-semibold">{t('about.title')}</h2>
            <a href={APP_REPO_URL} target="_blank" rel="noreferrer" className="flex items-center gap-1 text-xs text-cyan">
              ciliverse/cilikube <ExternalLink size={12} />
            </a>
          </div>
          <button className="shell-icon ml-auto cursor-pointer" aria-label={t('common.close')} onClick={onClose}><X /></button>
        </div>
        <div role="status" className={`mt-5 flex items-center gap-2 rounded-lg px-3 py-2.5 text-[13px] ${version.isFetching ? 'bg-mist text-text-dim' : mismatch || !backend ? 'bg-warn/10 text-warn' : 'bg-ok/10 text-ok'}`}>
          {version.isFetching ? <RefreshCw size={16} className="animate-spin" /> :
            mismatch || !backend ? <CircleAlert size={16} className="shrink-0" /> : <Check size={16} />}
          {version.isFetching ? t('common.loading') : !backend ? t('about.unavailable') :
            mismatch ? t('about.mismatch') : t('about.match')}
        </div>
        <dl className="my-4 divide-y divide-line text-[13px]">
          {rows.map(([label, value]) => (
            <div key={label} className="flex justify-between gap-3 py-2.5">
              <dt className="shrink-0 text-text-dim">{label}</dt>
              <dd className="select-text text-right font-mono text-xs break-all">{value}</dd>
            </div>
          ))}
        </dl>
        {copy === 'manual' && <textarea readOnly aria-label={t('about.copy')} value={details}
          className="hud-field mb-3 w-full p-2 text-xs" onFocus={event => event.target.select()} />}
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="outline" disabled={version.isFetching} onClick={() => {
            setCopy('idle')
            void version.refetch()
          }}><RefreshCw size={15} />{t('common.refresh')}</Button>
          <Button type="button" disabled={version.isFetching} onClick={async () => {
            try {
              await navigator.clipboard.writeText(details)
              setCopy('done')
            } catch {
              setCopy('manual')
            }
          }}>
            {copy === 'done' ? <Check size={15} /> : <Copy size={15} />}
            {t(copy === 'done' ? 'about.copied' : 'about.copy')}
          </Button>
        </div>
      </div>
    </dialog>,
    document.body,
  )
}

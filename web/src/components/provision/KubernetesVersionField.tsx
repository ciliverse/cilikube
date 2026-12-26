import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { KubernetesRelease } from '@/api/provision'
import { Input } from '@/components/ui'

const custom = '__custom__'

export function KubernetesVersionField({ value, releases, reference, onChange }: {
  value: string
  releases: KubernetesRelease[]
  reference: boolean
  onChange: (version: string) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [manual, setManual] = useState(false)
  const listed = releases.some((r) => r.patches.includes(value))
  return (
    <>
      <label htmlFor={id} className="text-xs text-text-dim">{t('provision.version')}</label>
      <select
        id={id}
        className="rounded border border-line bg-panel-solid px-3 py-2.5 text-sm text-text"
        value={manual || !value ? custom : value}
        onChange={(e) => {
          const next = e.target.value
          setManual(next === custom)
          onChange(next === custom ? value : next)
        }}
      >
        {value && !listed ? <option value={value}>{t('provision.versionCurrent', { version: value })}</option> : null}
        {releases.map((release) => (
          <optgroup key={release.minor} label={[
            'v' + release.minor,
            reference ? t('provision.versionReference') : '',
            release.verified ? '' : t('provision.versionUnverified'),
          ].filter(Boolean).join(' · ')}>
            {release.patches.map((patch) => <option key={patch} value={patch}>{patch}</option>)}
          </optgroup>
        ))}
        <option value={custom}>{t('provision.custom')}</option>
      </select>
      {manual || !value ? (
        <Input aria-label={t('provision.versionCustom')} value={value} placeholder="1.34.13" onChange={(e) => onChange(e.target.value)} />
      ) : null}
    </>
  )
}

import { useTranslation } from 'react-i18next'
import { ChoiceField } from './ChoiceField'

export function CNIRepositoryField({
  cni, value, onChange, resetKey = 0,
}: {
  cni: string
  value: string
  onChange: (repo: string) => void
  resetKey?: number
}) {
  const { t } = useTranslation()
  if (cni !== 'calico' && cni !== 'flannel') return null
  const upstream = cni === 'calico' ? 'docker.io/calico' : 'ghcr.io/flannel-io'
  const repos = [`m.daocloud.io/${upstream}`, ...(cni === 'calico' ? ['quay.io/calico'] : []), upstream]
  return (
    <div className="space-y-1">
      <ChoiceField
        label={t('provision.cniRepository')}
        value={value}
        resetKey={resetKey}
        placeholder={`registry.example.com/${cni}`}
        options={[
          { value: '', label: t('provision.cniRepositoryAuto') },
          ...repos.map((repo) => ({ value: repo, label: repo.startsWith('m.daocloud.io/') ? `DaoCloud · ${repo}` : repo })),
        ]}
        onChange={onChange}
      />
      <p className="text-xs text-text-dim">{t('provision.cniRepositoryHint', { image: cni === 'calico' ? 'cni:v3.29.2' : 'flannel:v0.26.4' })}</p>
    </div>
  )
}

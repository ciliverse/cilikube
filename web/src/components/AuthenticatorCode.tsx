import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui'

export function AuthenticatorCode({ value, onChange, disabled }: {
  value: string
  onChange: (code: string) => void
  disabled: boolean
}) {
  const { t } = useTranslation()
  return (
    <label className="block space-y-1.5">
      <span className="hud-label">{t('login.mfaCode')}</span>
      <Input
        className="h-12 text-center font-mono text-xl tracking-[0.35em] tabular-nums"
        inputMode="numeric"
        autoComplete="one-time-code"
        pattern="[0-9]{6}"
        placeholder="000000"
        value={value}
        onChange={(event) => onChange(event.target.value.replace(/\D/g, '').slice(0, 6))}
        autoFocus
        required
        disabled={disabled}
      />
    </label>
  )
}

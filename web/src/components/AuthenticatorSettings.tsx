import { useEffect, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldCheck } from 'lucide-react'
import { QRCodeSVG } from 'qrcode.react'
import { apiPost } from '@/lib/api'
import { Badge, Button } from '@/components/ui'
import { AuthenticatorCode } from '@/components/AuthenticatorCode'

type Enrollment = { secret: string; url: string }

export function AuthenticatorSettings({ enabled, busy, setBusy, refresh }: {
  enabled: boolean
  busy: boolean
  setBusy: (busy: boolean) => void
  refresh: (value?: boolean) => Promise<void>
}) {
  const { t } = useTranslation()
  const [setup, setSetup] = useState<Enrollment | null>(null)
  const [removing, setRemoving] = useState(false)
  const [code, setCode] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    if (!setup) return
    const timer = window.setTimeout(() => {
      setSetup(null)
      setCode('')
      setError('profilePage.setupExpired')
    }, 5 * 60_000)
    return () => window.clearTimeout(timer)
  }, [setup])

  function reset() {
    setSetup(null)
    setRemoving(false)
    setCode('')
    setError('')
  }

  async function begin() {
    reset()
    if (enabled) {
      setRemoving(true)
      return
    }
    setBusy(true)
    try {
      setSetup(await apiPost<Enrollment>('/api/v1/auth/mfa/setup', {}))
    } catch {
      setError('profilePage.setupFailed')
      await refresh()
    } finally {
      setBusy(false)
    }
  }

  async function confirm(event: FormEvent) {
    event.preventDefault()
    if (busy || code.length !== 6 || (!setup && !removing)) return
    setBusy(true)
    setError('')
    try {
      await apiPost(removing ? '/api/v1/auth/mfa/disable' : '/api/v1/auth/mfa/enable', { code })
      reset()
      await refresh(!removing)
    } catch (e) {
      setCode('')
      if (e instanceof Error && e.message === 'invalid authenticator code') {
        setError('profilePage.invalidCode')
      } else {
        reset()
        setError('profilePage.verificationFailed')
        await refresh()
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="space-y-3" aria-label={t('profilePage.security')}>
      <div className="flex flex-wrap items-center gap-2">
        <ShieldCheck aria-hidden size={18} className="text-cyan" />
        <h2 className="font-semibold">{t('profilePage.security')}</h2>
        <span role="status">
          <Badge tone={enabled ? 'ok' : 'neutral'}>
            {t(enabled ? 'profilePage.mfaOn' : 'profilePage.mfaOff')}
          </Badge>
        </span>
      </div>
      <p className="text-sm leading-relaxed text-text-dim">
        {t(removing ? 'profilePage.removeHint' : setup ? 'profilePage.scanHint' : 'profilePage.securityHint')}
      </p>
      {setup && (
        <div className="space-y-2 rounded-lg border border-line bg-mist p-3">
          <QRCodeSVG
            className="mx-auto h-auto max-w-full rounded-md"
            value={setup.url}
            size={184}
            level="M"
            marginSize={4}
            title={t('profilePage.qrLabel')}
          />
          <details className="text-sm">
            <summary className="cursor-pointer text-cyan">{t('profilePage.manualKey')}</summary>
            <code className="mt-2 block select-all break-all font-mono text-sm">{setup.secret}</code>
          </details>
        </div>
      )}
      {error && <p role="alert" className="text-sm text-danger">{t(error)}</p>}
      {setup || removing ? (
        <form onSubmit={confirm} className="max-w-sm space-y-3">
          <AuthenticatorCode value={code} onChange={setCode} disabled={busy} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant={removing ? 'danger' : 'primary'} disabled={busy || code.length !== 6}>
              {t(removing ? 'profilePage.confirmDisable' : 'profilePage.enableMfa')}
            </Button>
            <Button type="button" variant="ghost" disabled={busy} onClick={reset}>
              {t('common.cancel')}
            </Button>
          </div>
        </form>
      ) : (
        <Button type="button" variant={enabled ? 'outline' : 'primary'} disabled={busy} onClick={begin}>
          {t(enabled ? 'profilePage.disableMfa' : 'profilePage.setupMfa')}
        </Button>
      )}
    </section>
  )
}

import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { KeyRound } from 'lucide-react'
import { apiDelete, apiGet, apiPost } from '@/lib/api'
import { supportsPasskeys } from '@/api/auth'
import { Button } from '@/components/ui'

type Passkey = { id: number; created_at: string }

export function PasskeySettings({ busy, setBusy }: {
  busy: boolean
  setBusy: (value: boolean) => void
}) {
  const { t, i18n } = useTranslation()
  const [removing, setRemoving] = useState<number>()
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const supported = supportsPasskeys()
  const keys = useQuery({
    queryKey: ['passkeys'],
    queryFn: () => apiGet<Passkey[]>('/api/v1/auth/passkeys'),
  })

  function reset() {
    setMessage('')
    setError('')
    setRemoving(undefined)
  }

  async function register() {
    reset()
    setBusy(true)
    try {
      const begin = await apiPost<{
        session_id: string
        options: { publicKey: PublicKeyCredentialCreationOptionsJSON }
      }>('/api/v1/auth/passkey/register/begin', {})
      const credential = await navigator.credentials.create({
        publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(begin.options.publicKey),
      })
      if (!(credential instanceof PublicKeyCredential)) {
        setError('login.passkeyCancelled')
        return
      }
      await apiPost(`/api/v1/auth/passkey/register/finish?session_id=${encodeURIComponent(begin.session_id)}`, credential.toJSON())
      setMessage('profilePage.passkeyAdded')
      await keys.refetch()
    } catch (err) {
      setError(err instanceof DOMException && err.name === 'NotAllowedError'
        ? 'login.passkeyCancelled' : 'profilePage.passkeyAddFailed')
    } finally {
      setBusy(false)
    }
  }

  async function remove(id: number) {
    reset()
    setBusy(true)
    try {
      await apiDelete(`/api/v1/auth/passkeys/${id}`)
      setMessage('profilePage.passkeyRemoved')
      await keys.refetch()
    } catch {
      setError('profilePage.passkeyRemoveFailed')
      await keys.refetch()
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="space-y-3 border-t border-line pt-4" aria-label={t('profilePage.passkeys')}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="inline-flex items-center gap-2 font-semibold">
          <KeyRound aria-hidden size={18} className="shrink-0 text-cyan" />
          {t('profilePage.passkeys')}
        </h2>
        <Button type="button" variant="outline" disabled={busy || !supported} onClick={register}>
          {t('profilePage.addPasskey')}
        </Button>
      </div>
      {!supported && <p className="text-sm text-text-dim">{t('login.passkeyUnavailable')}</p>}
      {error && <p role="alert" className="text-sm text-danger">{t(error)}</p>}
      {message && <p role="status" className="text-sm text-ok">{t(message)}</p>}
      {keys.isError ? (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <p role="alert" className="text-warn">{t('profilePage.passkeysUnavailable')}</p>
          <Button type="button" variant="ghost" disabled={keys.isFetching} onClick={() => void keys.refetch()}>
            {t('common.refresh')}
          </Button>
        </div>
      ) : keys.isPending ? (
        <p className="text-sm text-text-dim">{t('common.loading')}</p>
      ) : !keys.data?.length ? (
        <p className="text-sm text-text-dim">{t('profilePage.noPasskeys')}</p>
      ) : (
        <ul className="space-y-2">
          {keys.data.map(({ id, created_at }) => (
            <li key={id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-mist px-3 py-2">
              <div className="space-y-1 text-sm">
                <p className="font-medium">Passkey #{id}</p>
                <time dateTime={created_at} className="text-xs text-text-dim">
                  {t('profilePage.keyCreated', { time: new Date(created_at).toLocaleString(i18n.language) })}
                </time>
              </div>
              {removing === id ? (
                <div className="w-full space-y-2">
                  <p role="alert" className="text-sm">{t('profilePage.removeKeyHint', { id })}</p>
                  <div className="flex flex-wrap gap-2">
                    <Button type="button" variant="danger" disabled={busy} onClick={() => void remove(id)}>
                      {t('profilePage.confirmRemove')}
                    </Button>
                    <Button type="button" variant="ghost" disabled={busy} onClick={reset}>
                      {t('common.cancel')}
                    </Button>
                  </div>
                </div>
              ) : (
                <Button type="button" variant="ghost" className="px-2 text-sm hover:text-danger"
                  disabled={busy} onClick={() => { reset(); setRemoving(id) }}>
                  {t('profilePage.removePasskey')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

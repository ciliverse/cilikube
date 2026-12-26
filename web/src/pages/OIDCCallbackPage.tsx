import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { finishOIDC } from '@/api/oidc'
import { useAuth } from '@/store/auth'

export function OIDCCallbackPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { applySession } = useAuth()
  const [error, setError] = useState('')
  const request = useRef<ReturnType<typeof finishOIDC> | null>(null)

  useEffect(() => {
    let active = true
    // The authorization code is single-use, including under Strict Mode.
    request.current ??= finishOIDC()
    void request.current.then(result => {
      if (!active) return
      applySession(result)
      navigate('/projects', { replace: true })
    }).catch(err => {
      if (!active) return
      const status = isAxiosError(err) ? err.response?.status : 0
      setError(status === 403 ? 'unmapped' : status === 503 ? 'unavailable' : 'retry')
    })
    return () => { active = false }
  }, [applySession, navigate])

  return <main className="grid min-h-dvh place-content-center px-4">
    <section className="hud-panel w-full max-w-md space-y-3 rounded-lg p-6">
      <h1 className="text-lg font-semibold">{t('oidc.title')}</h1>
      {error ? <>
        <p className="text-sm text-danger" role="alert">{t('oidc.' + error)}</p>
        <Link className="inline-block text-cyan underline" to="/login" replace>{t('login.backToPassword')}</Link>
      </> : <p role="status" className="text-sm text-text-dim">{t('oidc.verifying')}</p>}
    </section>
  </main>
}

import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useAuth } from '@/store/auth'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  fetchOAuthAuthURL,
  fetchOAuthProviders,
  unlinkOAuthAccount,
  type LinkedOAuthProvider,
} from '@/api/auth'
import { apiGet, apiPut } from '@/lib/api'
import { PasskeySettings } from '@/components/PasskeySettings'
import { AuthenticatorSettings } from '@/components/AuthenticatorSettings'
import { Badge, Button, Card, PageHeader } from '@/components/ui'

type Profile = {
  auth_source?: string
  id?: number
  username?: string
  email?: string
  display_name?: string
  avatar_url?: string
  role?: string
  roles?: string[]
  is_active?: boolean
  totp_enabled: boolean
  account_read_only?: boolean
  email_verified?: boolean
  last_login?: string
  oauth_providers?: LinkedOAuthProvider[]
}

export function ProfilePage() {
  const { t, i18n } = useTranslation()
  const [params, setParams] = useSearchParams()
  const { clearSession, user } = useAuth()
  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const queryClient = useQueryClient()
  const q = useQuery({
    queryKey: ['profile'],
    queryFn: () => apiGet<Profile>('/api/v1/profile'),
  })

  const providersQ = useQuery({
    queryKey: ['oauth-providers-public'],
    queryFn: () => fetchOAuthProviders(),
  })

  const savedEmail = q.data?.email || ''
  const savedDisplayName = q.data?.display_name || ''
  useEffect(() => {
    setEmail(savedEmail)
    setDisplayName(savedDisplayName)
  }, [savedEmail, savedDisplayName])

  useEffect(() => {
    if (params.get('oauth') === 'linked') {
      setMsg(t('profilePage.githubLinked'))
      const next = new URLSearchParams(params)
      next.delete('oauth')
      setParams(next, { replace: true })
      void q.refetch()
    }
  }, [params, q, setParams, t])

  const saveProfile = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await apiPut('/api/v1/profile', {
        email: email.trim(),
        display_name: displayName.trim(),
        avatar_url: q.data?.avatar_url || '',
      })
      setMsg(t('profilePage.profileUpdated'))
      await q.refetch()
    } catch (e: any) {
      setErr(e?.message || t('profilePage.updateFailed'))
    } finally {
      setBusy(false)
    }
  }

  const changePassword = async () => {
    if (busy) return
    setMsg('')
    if (!oldPassword || !newPassword) {
      setErr(t('profilePage.passwordsRequired'))
      return
    }
    if (newPassword === oldPassword) {
      setErr(t('forcePassword.samePassword'))
      return
    }
    if (newPassword !== confirmPassword) {
      setErr(t('forcePassword.mismatch'))
      return
    }
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await apiPut('/api/v1/profile/password', {
        old_password: oldPassword,
        new_password: newPassword,
      })
      setOldPassword('')
      setNewPassword('')
      setConfirmPassword('')
      clearSession('passwordChanged')
    } catch (e: any) {
      setErr(e?.message || t('profilePage.passwordChangeFailed'))
    } finally {
      setBusy(false)
    }
  }

  const linkGitHub = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      const data = await fetchOAuthAuthURL('github', 'cilikube_link')
      if (!data?.auth_url) throw new Error(t('profilePage.githubAuthUrlFailed'))
      window.location.href = data.auth_url
    } catch (e: any) {
      setErr(e?.response?.data?.error || e?.message || t('profilePage.githubLinkFailed'))
      setBusy(false)
    }
  }

  const unlinkGitHub = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await unlinkOAuthAccount('github')
      setMsg(t('profilePage.githubUnlinked'))
      await q.refetch()
    } catch (e: any) {
      setErr(e?.response?.data?.error || e?.message || t('profilePage.unlinkFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function refreshSecurity(enabled?: boolean) {
    if (enabled !== undefined) {
      queryClient.setQueryData<Profile>(['profile'], current =>
        current ? { ...current, totp_enabled: enabled } : current,
      )
    }
    await q.refetch()
  }

  const profile = q.data
  const federated = (profile?.auth_source ?? user?.auth_source) === 'oidc'
  const roles = profile?.roles?.length ? profile.roles : profile?.role ? [profile.role] : []
  const linked = profile?.oauth_providers || []
  const githubLinked = linked.some((p) => p.provider === 'github')
  const githubReady = Boolean(
    providersQ.data?.providers?.some((p) => p.name === 'github' && p.login_ready),
  )

  return (
    <div className="flex w-full min-w-0 flex-col gap-4">
      <PageHeader title={t('profilePage.title')} subtitle={t('profilePage.subtitle')} />
      {err ? (
        <div role="alert" className="rounded border border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">{err}</div>
      ) : null}
      {msg ? (
        <div role="status" className="rounded border border-ok/30 bg-ok/10 px-4 py-2 text-sm text-ok">{msg}</div>
      ) : null}

      {profile?.account_read_only && (
        <p role="status" className="rounded-lg border border-line bg-mist px-4 py-3 text-sm text-text-dim">
          {t('profilePage.readOnly')}
        </p>
      )}
      {q.isError && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-danger">
          {t('profilePage.securityUnavailable')}
          <Button type="button" variant="outline" onClick={() => void q.refetch()}>{t('common.refresh')}</Button>
        </div>
      )}
      <fieldset
        className="grid min-w-0 items-start gap-4 lg:grid-cols-2"
        disabled={!profile || q.isError || profile.account_read_only}
      >
        <div className="min-w-0 space-y-4">
          <Card className="min-w-0 space-y-3 p-4 sm:p-5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="break-words text-base font-semibold">
                {profile?.username || '—'}
              </span>
              {roles.map((r) => (
                <Badge key={r} tone="accent">
                  {r}
                </Badge>
              ))}
            </div>
            <p className="text-xs text-text-dim">
              {t('profilePage.accountMeta', {
                lastLogin: profile?.last_login ? new Date(profile.last_login).toLocaleString(i18n.language) : '—',
                active: profile?.is_active === false ? t('common.no') : t('common.yes'),
              })}
            </p>
            <label className="block space-y-1">
              <span className="hud-label">{t('profilePage.email')}</span>
              <input className="hud-field w-full" value={email} onChange={(e) => setEmail(e.target.value)} />
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('profilePage.displayName')}</span>
              <input
                className="hud-field w-full"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
              />
            </label>
            <Button type="button" disabled={busy || !profile || q.isError} onClick={() => void saveProfile()}>
              {t('profilePage.saveProfile')}
            </Button>
          </Card>

          {!federated && <Card className="min-w-0 space-y-3 p-4 sm:p-5">
            <form className="space-y-3" onSubmit={(e) => {
              e.preventDefault()
              void changePassword()
            }}>
              <h2 className="break-words text-base font-semibold">
                {t('profile.changePassword')}
              </h2>
              <p className="text-sm text-text-dim">{t('profilePage.passwordHint')}</p>
              <label className="block space-y-1">
                <span className="hud-label">{t('forcePassword.oldPassword')}</span>
                <input
                  type="password"
                  required
                  className="hud-field w-full"
                  value={oldPassword}
                  onChange={(e) => setOldPassword(e.target.value)}
                  autoComplete="current-password"
                />
              </label>
              <label className="block space-y-1">
                <span className="hud-label">{t('forcePassword.newPassword')}</span>
                <input
                  type="password"
                  required
                  className="hud-field w-full"
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  autoComplete="new-password"
                />
              </label>
              <label className="block space-y-1">
                <span className="hud-label">{t('forcePassword.confirmPassword')}</span>
                <input
                  type="password"
                  required
                  className="hud-field w-full"
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  autoComplete="new-password"
                />
              </label>
              <Button type="submit" disabled={busy}>
                {t('profilePage.updatePassword')}
              </Button>
            </form>
          </Card>}
        </div>
        {federated ? <Card className="min-w-0 space-y-2 p-4 sm:p-5">
          <h2 className="font-semibold">{t('oidc.title')}</h2>
          <p className="text-sm text-text-dim">{t('oidc.managed')}</p>
        </Card> : <div className="min-w-0 space-y-4">
          <Card className="min-w-0 space-y-4 p-4 sm:p-5">
            {q.isError ? null : !q.isLoading && typeof profile?.totp_enabled !== 'boolean' ? (
              <div role="alert" className="space-y-2 text-sm text-warn">
                <p>{t('profilePage.securityUnavailable')}</p>
                <Button type="button" variant="outline" onClick={() => void q.refetch()}>{t('common.refresh')}</Button>
              </div>
            ) : profile ? (
              <AuthenticatorSettings
                key={String(profile.totp_enabled)}
                enabled={profile.totp_enabled}
                busy={busy}
                setBusy={setBusy}
                refresh={refreshSecurity}
              />
            ) : <p className="text-sm text-text-dim">{t('common.loading')}</p>}
            <PasskeySettings busy={busy} setBusy={setBusy} />
          </Card>
          <Card className="min-w-0 space-y-3 p-4 sm:p-5">
            <h2 className="break-words text-base font-semibold">
              {t('profilePage.linkedLogins')}
            </h2>
            <p className="text-sm leading-relaxed text-text-dim">{t('profilePage.linkedLoginsHint')}</p>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm">GitHub</span>
              <Badge tone={githubLinked ? 'ok' : 'neutral'}>
                {githubLinked ? t('profilePage.linked') : t('profilePage.notLinked')}
              </Badge>
            </div>
            {githubLinked ? (
              <Button type="button" variant="outline" disabled={busy} onClick={() => void unlinkGitHub()}>
                {t('profilePage.unlinkGithub')}
              </Button>
            ) : (
              <Button
                type="button"
                disabled={busy || !githubReady}
                onClick={() => void linkGitHub()}
              >
                {t('profilePage.linkGithub')}
              </Button>
            )}
            {!githubReady ? (
              <p className="text-xs text-warn">{t('profilePage.githubNotReady')}</p>
            ) : null}
          </Card>
        </div>}
      </fieldset>
    </div>
  )
}

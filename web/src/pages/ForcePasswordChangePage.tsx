import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/store/auth'
import { apiPost } from '@/lib/api'
import { login as loginApi } from '@/api/auth'
import { Button, Input, PageHeader } from '@/components/ui'

export function ForcePasswordChangePage() {
  const { t } = useTranslation()
  const { user, applySession, clearSession, logout } = useAuth()
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [changed, setChanged] = useState(false)

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (busy) return
    setError('')
    if (newPassword.length < 8) {
      setError(t('forcePassword.tooShort'))
      return
    }
    if (newPassword === oldPassword) {
      setError(t('forcePassword.samePassword'))
      return
    }
    if (newPassword === '12345678') {
      setError(t('forcePassword.notDefault'))
      return
    }
    if (newPassword !== confirm) {
      setError(t('forcePassword.mismatch'))
      return
    }
    setBusy(true)
    try {
      await apiPost('/api/v1/auth/change-password', {
        old_password: oldPassword,
        new_password: newPassword,
      })
    } catch (err: any) {
      setError(err?.response?.data?.message || err?.message || t('common.failed'))
      setBusy(false)
      return
    }
    // The password endpoint has already revoked the old sessions. Logging
    // out with the expired token would redirect before sign-in completes.
    setChanged(true)
    setOldPassword('')
    setNewPassword('')
    setConfirm('')
    try {
      const result = await loginApi(user?.username || '', newPassword)
      if (!result.mfa_required && result.token) {
        applySession(result)
        return
      }
    } catch {
      // The change succeeded even if automatic sign-in failed.
    }
    clearSession('passwordChanged')
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="hud-panel w-full max-w-md space-y-4 p-6">
        <PageHeader title={t('forcePassword.title')} subtitle={t('forcePassword.subtitle')} />
        {changed && <p role="status" className="text-sm text-cyan">{t('forcePassword.successRelogin')}</p>}
        {error ? (
          <div role="alert" className="rounded border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
            {error}
          </div>
        ) : null}
        <form className="space-y-3" onSubmit={(e) => void onSubmit(e)}>
          <label className="block space-y-1 text-sm">
            <span className="hud-label">{t('forcePassword.oldPassword')}</span>
            <Input
              disabled={busy}
              type="password"
              autoComplete="current-password"
              value={oldPassword}
              onChange={(e) => setOldPassword(e.target.value)}
              required
            />
          </label>
          <label className="block space-y-1 text-sm">
            <span className="hud-label">{t('forcePassword.newPassword')}</span>
            <Input
              disabled={busy}
              type="password"
              autoComplete="new-password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              required
              minLength={8}
            />
          </label>
          <label className="block space-y-1 text-sm">
            <span className="hud-label">{t('forcePassword.confirmPassword')}</span>
            <Input
              disabled={busy}
              type="password"
              autoComplete="new-password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              required
              minLength={8}
            />
          </label>
          <Button type="submit" disabled={busy} className="w-full">
            {busy ? t('common.loading') : t('forcePassword.submit')}
          </Button>
          <Button type="button" disabled={busy} variant="ghost" className="w-full" onClick={() => void logout()}>
            {t('nav.logout')}
          </Button>
        </form>
      </div>
    </div>
  )
}

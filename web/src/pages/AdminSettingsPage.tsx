import { OIDCPanel } from '@/components/OIDCPanel'
import { AvailabilityPanel } from '@/components/AvailabilityPanel'
import { Link } from 'react-router-dom'
import { validAuditRetention } from '@/lib/auditMaintenance'
import { useEffect, useState } from 'react'
import { useCluster } from '@/store/cluster'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiGet, apiPost, apiPut } from '@/lib/api'
import { useAuth } from '@/store/auth'
import { Badge, Button, Card, PageHeader } from '@/components/ui'
import { useTheme } from '@/theme/useTheme'
import { FONT_PACKS, getStoredFontId, setFontId } from '@/theme/fonts'
import { switchTheme } from '@/theme/switchTheme'
import { formatAppVersion } from '@/lib/version'
import { useTranslation } from 'react-i18next'

type AISettings = {
  enabled: boolean
  provider: string
  model: string
  base_url: string
  api_key_set: boolean
  ready: boolean
  default_openai_model?: string
}

type AISettingsDraft = Pick<AISettings, 'enabled' | 'provider' | 'model' | 'base_url'> & { api_key: string }

export function AdminSettingsPage() {
  const { t } = useTranslation()
  const { clusters } = useCluster()
  const queryClient = useQueryClient()
  const { isAdmin } = useAuth()
  const { themeId, themes } = useTheme()
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [fontPref, setFontPref] = useState(getStoredFontId)
  const [ldapUser, setLdapUser] = useState('')

  const [oauth, setOauth] = useState({
    allow_registration: false,
    auto_link_accounts: false,
    github_enabled: false,
    github_client_id: '',
    github_client_secret: '',
    github_redirect_url: '',
    github_configured: false,
    github_secret_set: false,
  })
  const [security, setSecurity] = useState<any>(null)
  const [prefs, setPrefs] = useState<any>(null)
  const [aiDraft, setAiDraft] = useState<AISettingsDraft | null>(null)
  const [prom, setProm] = useState({
    enabled: false,
    url: '',
    cluster_urls: {} as Record<string, string>,
    timeout: '15s',
    mode: 'off',
    showcase: false,
  })

  const systemQ = useQuery({
    queryKey: ['settings-system'],
    enabled: isAdmin,
    queryFn: () => apiGet<any>('/api/v1/settings/system'),
  })
  const oauthQ = useQuery({
    queryKey: ['settings-oauth'],
    enabled: isAdmin,
    queryFn: () => apiGet<any>('/api/v1/settings/oauth'),
  })
  const securityQ = useQuery({
    queryKey: ['settings-security'],
    enabled: isAdmin,
    queryFn: () => apiGet<any>('/api/v1/settings/security'),
  })
  const prefsQ = useQuery({
    queryKey: ['settings-preferences'],
    enabled: isAdmin,
    queryFn: () => apiGet<any>('/api/v1/settings/preferences'),
  })
  const aiQ = useQuery({
    queryKey: ['settings-ai'],
    enabled: isAdmin,
    queryFn: () => apiGet<AISettings>('/api/v1/settings/ai'),
  })
  // A background refresh must never replace an edit or cache a new API key.
  const ai = aiDraft ?? {
    enabled: Boolean(aiQ.data?.enabled),
    provider: aiQ.data?.provider || 'mock',
    base_url: aiQ.data?.base_url || '',
    model: aiQ.data?.model || '',
    api_key: '',
  }
  const promQ = useQuery({
    queryKey: ['settings-prometheus'],
    enabled: isAdmin,
    queryFn: () => apiGet<any>('/api/v1/settings/prometheus'),
  })

  useEffect(() => {
    if (oauthQ.data) {
      const github = (oauthQ.data.providers || []).find((p: any) => p.name === 'github')
      const defaultRedirect =
        typeof window !== 'undefined'
          ? `${window.location.origin}/login/oauth/callback`
          : 'http://localhost:8888/login/oauth/callback'
      setOauth((prev) => ({
        ...prev,
        allow_registration: Boolean(oauthQ.data.settings?.allow_registration),
        auto_link_accounts: Boolean(oauthQ.data.settings?.auto_link_accounts),
        github_enabled: Boolean(github?.enabled),
        github_client_id: github?.client_id || '',
        github_redirect_url: github?.redirect_url || defaultRedirect,
        github_configured: Boolean(github?.configured),
        github_secret_set: Boolean(github?.client_secret_set),
        // never echo secret back into the editable field
        github_client_secret: '',
      }))
    }
  }, [oauthQ.data])

  useEffect(() => {
    if (securityQ.data) setSecurity(structuredClone(securityQ.data))
  }, [securityQ.data])

  useEffect(() => {
    if (prefsQ.data) setPrefs(structuredClone(prefsQ.data))
  }, [prefsQ.data])

  useEffect(() => {
    if (promQ.data) {
      setProm({
        enabled: Boolean(promQ.data.enabled),
        url: String(promQ.data.url || ''),
        cluster_urls: promQ.data.cluster_urls || {},
        timeout: String(promQ.data.timeout || '15s'),
        mode: String(promQ.data.mode || 'off'),
        showcase: Boolean(promQ.data.showcase),
      })
    }
  }, [promQ.data])

  if (!isAdmin) {
    return (
      <div className="rounded border border-warn/40 bg-warn/10 px-5 py-8 text-sm text-warn">
        {t('adminSettings.adminRequired')}
      </div>
    )
  }

  const saveOauth = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      const defaultRedirect = `${window.location.origin}/login/oauth/callback`
      const body: Record<string, unknown> = {
        allow_registration: oauth.allow_registration,
        auto_link_accounts: oauth.auto_link_accounts,
        github_enabled: oauth.github_enabled,
        github_client_id: oauth.github_client_id,
        github_redirect_url: oauth.github_redirect_url.trim() || defaultRedirect,
      }
      if (oauth.github_client_secret.trim()) {
        body.github_client_secret = oauth.github_client_secret.trim()
      }
      await apiPut('/api/v1/settings/oauth', body)
      setMsg(t('adminSettings.oauthSaved'))
      setOauth((o) => ({ ...o, github_client_secret: '' }))
      await oauthQ.refetch()
      await systemQ.refetch()
    } catch (e: any) {
      setErr(e?.message || t('adminSettings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const oauthLoginReady = oauth.github_enabled && Boolean(oauth.github_client_id.trim())

  const saveSecurity = async () => {
    if (!security) return
    if (!validAuditRetention(security.audit_settings?.retention_days)) {
      setErr(t('auditOps.invalid'))
      return
    }
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await apiPut('/api/v1/settings/security', security)
      setMsg(t('adminSettings.securitySaved'))
      await securityQ.refetch()
    } catch (e: any) {
      setErr(e?.message || t('adminSettings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const savePrefs = async () => {
    if (!prefs) return
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      const nextTheme = prefs.ui_settings?.default_theme || 'paper'
      await apiPut('/api/v1/settings/preferences', prefs)
      // Apply immediately — server prefs alone do not drive the live UI
      switchTheme(nextTheme)
      setFontId(fontPref)
      setMsg(t('adminSettings.preferencesSaved'))
      await prefsQ.refetch()
    } catch (e: any) {
      setErr(e?.message || t('adminSettings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const saveAi = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      const body: Record<string, unknown> = {
        enabled: ai.enabled,
        provider: ai.provider,
        base_url: ai.base_url,
        model: ai.model,
      }
      if (ai.api_key.trim()) body.api_key = ai.api_key.trim()
      const saved = await apiPut<AISettings>('/api/v1/settings/ai', body)
      await queryClient.cancelQueries({ queryKey: ['settings-ai'] })
      queryClient.setQueryData(['settings-ai'], saved)
      setAiDraft(null)
      setMsg(t('adminSettings.aiSaved'))
      await Promise.all([systemQ.refetch(), queryClient.invalidateQueries({ queryKey: ['ai-status'] })])
    } catch (e: any) {
      setErr(e?.message || t('adminSettings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const saveProm = async () => {
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await apiPut('/api/v1/settings/prometheus', {
        enabled: prom.enabled,
        url: prom.url.trim(),
        cluster_urls: prom.cluster_urls,
        timeout: prom.timeout.trim() || '15s',
      })
      setMsg(t('adminSettings.prometheusSaved'))
      await promQ.refetch()
      for (const key of ['prometheus-status', 'prom-range', 'topology-traffic', 'settings-system']) {
        void queryClient.invalidateQueries({ queryKey: [key] })
      }
      await systemQ.refetch()
    } catch (e: any) {
      setErr(e?.message || t('adminSettings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  const sys = systemQ.data
  const managed = Boolean(sys?.high_availability)
  const defaultOpenAIModel = aiQ.data?.default_openai_model || ''
  const aiReadOnly = !aiQ.data || managed || busy
  const flagLabel = (on: unknown) => (on ? t('adminSettings.on') : t('adminSettings.off'))
  const promTone =
    prom.mode === 'showcase' || (prom.enabled && (prom.url || Object.values(prom.cluster_urls).some(Boolean))) ? 'ok' : prom.enabled ? 'warn' : 'neutral'

  return (
    <div className="flex w-full min-w-0 flex-col gap-4">
      <PageHeader title={t('adminPages.settingsTitle')} subtitle={t('adminPages.settingsSubtitle')} />
      {err ? (
        <div className="rounded border border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">{err}</div>
      ) : null}
      {msg ? (
        <div className="rounded border border-ok/30 bg-ok/10 px-4 py-2 text-sm text-ok">{msg}</div>
      ) : null}

      <Card className="space-y-2 p-5">
        <h2 className="font-display text-lg font-bold tracking-[0.12em]">
          {t('adminSettings.sectionSystem')}
        </h2>
        <div className="flex flex-wrap gap-2 text-sm">
          <Badge tone="accent">{t('about.frontend')} {formatAppVersion()}</Badge>
          <Badge tone={sys?.version && formatAppVersion(sys.version) !== formatAppVersion() ? 'warn' : 'neutral'}>
            {t('about.backend')} {sys?.version ? formatAppVersion(sys.version) : '—'}
          </Badge>
          <Badge tone="neutral">{sys?.environment || '—'}</Badge>
          <Badge tone="neutral">{sys?.go_version || '—'}</Badge>
        </div>
        {sys?.features ? (
          <p className="text-xs text-text-dim">
            {t('adminSettings.featuresLine', {
              oauth: flagLabel(sys.features.oauth_enabled),
              rbac: flagLabel(sys.features.rbac_enabled),
              audit: flagLabel(sys.features.audit_log_enabled),
              ai: flagLabel(sys.features.ai_enabled),
              prometheus: flagLabel(sys.features.prometheus_enabled),
            })}
          </p>
        ) : null}
      </Card>

      <AvailabilityPanel />
      <OIDCPanel />

      <Card className="space-y-3 p-5">
        <h2 className="font-display text-lg font-bold tracking-[0.12em]">{t('adminSettings.ldapTitle')}</h2>
        <p className="text-xs text-text-dim">{t('adminSettings.ldapHint')}</p>
        <label className="block space-y-1">
          <span className="hud-label">{t('adminSettings.ldapUser')}</span>
          <input className="hud-field" value={ldapUser} onChange={(e) => setLdapUser(e.target.value)} />
        </label>
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => {
            setBusy(true)
            setErr('')
            setMsg('')
            apiPost<{ message: string }>('/api/v1/auth/admin/ldap/test', { username: ldapUser })
              .then((data) => setMsg(data.message))
              .catch((e: any) => setErr(e?.message || t('login.requestFailed')))
              .finally(() => setBusy(false))
          }}
        >
          {t('adminSettings.ldapTest')}
        </Button>
      </Card>

      <Card className="space-y-3 p-5">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-display text-lg font-bold tracking-[0.12em]">AI</h2>
          <Badge tone={aiQ.data?.ready ? 'ok' : 'warn'}>
            {aiQ.data?.ready ? t('adminSettings.ready') : t('adminSettings.notReady')}
          </Badge>
        </div>
        {defaultOpenAIModel && (
          <p className="text-xs text-text-dim">{t('adminPages.aiHint', { model: defaultOpenAIModel })}</p>
        )}
        <p className="text-xs leading-relaxed text-text-dim">{t('adminSettings.mcpHint')}</p>
        <code className="block overflow-x-auto rounded border border-line bg-mist px-3 py-2 font-mono text-[11px] text-text">
          {'POST /api/v1/ai/mcp?clusterId=<id>'}
        </code>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={ai.enabled}
            disabled={aiReadOnly}
            onChange={(e) => setAiDraft({ ...ai, enabled: e.target.checked })}
          />
          {t('adminSettings.enableAi')}
        </label>
        <div className="grid gap-3 md:grid-cols-2">
          <label className="block space-y-1">
            <span className="hud-label">{t('adminSettings.provider')}</span>
            <select
              className="hud-field"
              value={ai.provider}
              disabled={aiReadOnly}
              onChange={(e) => setAiDraft({
                ...ai,
                provider: e.target.value,
                model: ai.provider === 'mock' && ai.model === 'mock' ? '' : ai.model,
              })}
            >
              <option value="mock">{t('adminSettings.providerMock')}</option>
              <option value="openai">openai-compatible</option>
            </select>
          </label>
          <label className="block space-y-1">
            <span className="hud-label">{t('adminSettings.model')}</span>
            <input
              className="hud-field font-mono text-xs"
              value={ai.provider === 'mock' ? 'mock' : ai.model}
              disabled={aiReadOnly || ai.provider === 'mock'}
              onChange={(e) => setAiDraft({ ...ai, model: e.target.value })}
              placeholder={defaultOpenAIModel}
            />
            {defaultOpenAIModel && ai.provider === 'openai' && /^gpt-4o-mini(?:-2024-07-18)?$/.test(ai.model.trim()) && (
              <span className="block text-xs text-warn" role="status">
                {t('adminSettings.retiringModel', { model: defaultOpenAIModel })}
              </span>
            )}
          </label>
          <label className="block space-y-1 md:col-span-2">
            <span className="hud-label">{t('adminSettings.baseUrlOptional')}</span>
            <input
              className="hud-field font-mono text-xs"
              value={ai.base_url}
              disabled={aiReadOnly}
              onChange={(e) => setAiDraft({ ...ai, base_url: e.target.value })}
              placeholder="https://api.openai.com/v1"
            />
          </label>
          <label className="block space-y-1 md:col-span-2">
            <span className="hud-label">
              API Key{aiQ.data?.api_key_set ? t('adminSettings.secretSetSuffix') : ''}
            </span>
            <input
              type="password"
              className="hud-field font-mono text-xs"
              value={ai.api_key}
              disabled={aiReadOnly}
              onChange={(e) => setAiDraft({ ...ai, api_key: e.target.value })}
              placeholder={aiQ.data?.api_key_set ? '••••••••' : 'sk-…'}
              autoComplete="new-password"
            />
          </label>
        </div>
        <Button disabled={aiReadOnly} onClick={() => void saveAi()}>
          {t('adminSettings.saveAi')}
        </Button>
      </Card>

      <Card className="space-y-3 p-5">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-display text-lg font-bold tracking-[0.12em]">PROMETHEUS</h2>
          <Badge tone={promTone}>{prom.mode || 'off'}</Badge>
        </div>
        <p className="text-xs text-text-dim">{t('adminPages.promHint')}</p>
        {prom.showcase && !prom.enabled ? (
          <div className="rounded border border-cyan/30 bg-cyan/10 px-3 py-2 text-xs text-cyan">
            {t('adminPages.promShowcaseBanner')}
          </div>
        ) : null}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={prom.enabled}
            onChange={(e) => setProm((p) => ({ ...p, enabled: e.target.checked }))}
          />
          {t('adminSettings.enableRemoteProm')}
        </label>
        <div className="grid gap-3 md:grid-cols-2">
          <label className="block space-y-1 md:col-span-2">
            <span className="hud-label">{t('adminPages.promLegacy')}</span>
            <input
              className="hud-field font-mono text-xs"
              value={prom.url}
              onChange={(e) => setProm((p) => ({ ...p, url: e.target.value }))}
              placeholder="http://prometheus.monitoring.svc:9090"
            />
          </label>
          {Array.from(new Set([...clusters.map(c => c.id), ...Object.keys(prom.cluster_urls)])).map(id => (
            <label key={id} className="block min-w-0 space-y-1">
              <span className="hud-label break-all">{clusters.find(c => c.id === id)?.name} · {id}</span>
              <input
                className="hud-field font-mono text-xs"
                value={prom.cluster_urls[id] || ''}
                onChange={e => {
                  const url = e.target.value
                  setProm(p => ({ ...p, cluster_urls: { ...p.cluster_urls, [id]: url } }))
                }}
                placeholder="https://prometheus.example.com"
              />
            </label>
          ))}
          <label className="block space-y-1">
            <span className="hud-label">{t('adminSettings.timeout')}</span>
            <input
              className="hud-field font-mono text-xs"
              value={prom.timeout}
              onChange={(e) => setProm((p) => ({ ...p, timeout: e.target.value }))}
              placeholder="15s"
            />
          </label>
        </div>
        <Button disabled={busy || managed || !promQ.isSuccess} onClick={() => void saveProm()}>
          {t('adminSettings.saveProm')}
        </Button>
      </Card>

      <Card className="space-y-3 p-5">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-display text-lg font-bold tracking-[0.12em]">OAUTH</h2>
          <Badge tone={oauthLoginReady ? 'ok' : oauth.github_enabled ? 'warn' : 'neutral'}>
            {oauthLoginReady
              ? t('adminSettings.oauthLoginReady')
              : oauth.github_enabled
                ? t('adminSettings.oauthNeedsClientId')
                : t('adminSettings.off')}
          </Badge>
        </div>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={oauth.github_enabled}
            onChange={(e) => setOauth((o) => ({ ...o, github_enabled: e.target.checked }))}
          />
          {t('adminSettings.githubLoginEnabled')}
        </label>
        {oauth.github_enabled && !oauth.github_client_id.trim() ? (
          <div className="rounded border border-warn/40 bg-warn/10 px-3 py-2 text-xs text-warn">
            {t('adminSettings.githubMissingClientId')}
          </div>
        ) : null}
        <div className="grid gap-3 md:grid-cols-2">
          <label className="block space-y-1">
            <span className="hud-label">GitHub Client ID</span>
            <input
              className="hud-field font-mono text-xs"
              value={oauth.github_client_id}
              onChange={(e) => setOauth((o) => ({ ...o, github_client_id: e.target.value }))}
              placeholder="Iv1.xxxxxxxx"
              autoComplete="off"
            />
          </label>
          <label className="block space-y-1">
            <span className="hud-label">
              GitHub Client Secret
              {oauth.github_secret_set ? t('adminSettings.secretSetSuffix') : ''}
            </span>
            <input
              type="password"
              className="hud-field font-mono text-xs"
              value={oauth.github_client_secret}
              onChange={(e) => setOauth((o) => ({ ...o, github_client_secret: e.target.value }))}
              placeholder={oauth.github_secret_set ? '••••••••' : 'ghsecret…'}
              autoComplete="new-password"
            />
          </label>
        </div>
        <label className="block space-y-1">
          <span className="hud-label">{t('adminSettings.redirectUrl')}</span>
          <input
            className="hud-field font-mono text-xs"
            value={oauth.github_redirect_url}
            onChange={(e) => setOauth((o) => ({ ...o, github_redirect_url: e.target.value }))}
            placeholder={`${window.location.origin}/login/oauth/callback`}
          />
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={oauth.allow_registration}
            onChange={(e) => setOauth((o) => ({ ...o, allow_registration: e.target.checked }))}
          />
          {t('adminSettings.allowRegistration')}
        </label>
        <p className="text-xs text-text-dim">
          {t('adminSettings.newOauthUserPrefix')} <span className="text-warn">viewer</span>{' '}
          {t('adminSettings.newOauthUserSuffix')}
        </p>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={oauth.auto_link_accounts}
            onChange={(e) => setOauth((o) => ({ ...o, auto_link_accounts: e.target.checked }))}
          />
          {t('adminSettings.autoLinkAccounts')}
        </label>
        <Button type="button" disabled={busy || managed} onClick={() => void saveOauth()}>
          {t('adminSettings.saveOauth')}
        </Button>
      </Card>

      {security ? (
        <Card className="space-y-3 p-5">
          <h2 className="font-display text-lg font-bold tracking-[0.12em]">
            {t('adminSettings.sectionSecurity')}
          </h2>
          <div className="grid gap-3 md:grid-cols-3">
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.minPasswordLength')}</span>
              <input
                type="number"
                className="hud-field"
                value={security.password_policy?.min_length ?? 8}
                onChange={(e) =>
                  setSecurity((s: any) => ({
                    ...s,
                    password_policy: {
                      ...s.password_policy,
                      min_length: Number(e.target.value) || 0,
                    },
                  }))
                }
              />
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.sessionTimeout')}</span>
              <input
                type="number"
                className="hud-field"
                value={security.session_settings?.session_timeout ?? 0}
                onChange={(e) =>
                  setSecurity((s: any) => ({
                    ...s,
                    session_settings: {
                      ...s.session_settings,
                      session_timeout: Number(e.target.value) || 0,
                    },
                  }))
                }
              />
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.auditRetention')}</span>
              <input
                type="number"
                className="hud-field"
                min={1} max={3650} step={1} disabled={!!security.audit_settings?.auto_prune}
                value={security.audit_settings?.retention_days ?? 90}
                onChange={(e) =>
                  setSecurity((s: any) => ({
                    ...s,
                    audit_settings: {
                      ...s.audit_settings,
                      retention_days: Number(e.target.value) || 0,
                    },
                  }))
                }
              />
            </label>
          </div>
          <p className="text-xs leading-5 text-text-dim">
            {t(security.audit_settings?.auto_prune ? 'auditOps.managed' : 'auditOps.disabled')}{' '}
            <Link className="text-cyan hover:underline" to="/audit?view=maintenance">{t('auditOps.title')}</Link>
          </p>
          <div className="flex flex-wrap gap-4 text-sm">
            {(
              [
                ['require_uppercase', 'adminSettings.pwUppercase'],
                ['require_lowercase', 'adminSettings.pwLowercase'],
                ['require_numbers', 'adminSettings.pwNumbers'],
                ['require_symbols', 'adminSettings.pwSymbols'],
              ] as const
            ).map(([key, labelKey]) => (
              <label key={key} className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={Boolean(security.password_policy?.[key])}
                  onChange={(e) =>
                    setSecurity((s: any) => ({
                      ...s,
                      password_policy: { ...s.password_policy, [key]: e.target.checked },
                    }))
                  }
                />
                {t(labelKey)}
              </label>
            ))}
          </div>
          <div className="flex flex-wrap gap-4 text-sm">
            {(
              [
                ['log_login_attempts', 'adminSettings.logLogins'],
                ['log_api_calls', 'adminSettings.logApiCalls'],
                ['log_admin_actions', 'adminSettings.logAdminActions'],
              ] as const
            ).map(([key, labelKey]) => (
              <label key={key} className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={Boolean(security.audit_settings?.[key])}
                  onChange={(e) =>
                    setSecurity((s: any) => ({
                      ...s,
                      audit_settings: { ...s.audit_settings, [key]: e.target.checked },
                    }))
                  }
                />
                {t(labelKey)}
              </label>
            ))}
          </div>
          <Button type="button" disabled={busy || managed} onClick={() => void saveSecurity()}>
            {t('adminSettings.saveSecurity')}
          </Button>
        </Card>
      ) : null}

      {prefs ? (
        <Card className="space-y-3 p-5">
          <h2 className="font-display text-lg font-bold tracking-[0.12em]">
            {t('adminSettings.sectionPreferences')}
          </h2>
          <div className="grid gap-3 md:grid-cols-3">
            <label className="block space-y-1">
              <span className="hud-label">{t('userMenu.theme')}</span>
              <select
                className="hud-field"
                value={prefs.ui_settings?.default_theme || themeId || 'paper'}
                onChange={(e) => {
                  const id = e.target.value
                  setPrefs((p: any) => ({
                    ...p,
                    ui_settings: { ...p.ui_settings, default_theme: id },
                  }))
                  switchTheme(id)
                }}
              >
                {themes.map((theme) => (
                  <option key={theme.id} value={theme.id}>
                    {theme.name} ({theme.mode})
                  </option>
                ))}
              </select>
              <p className="text-[10px] text-text-dim">{t('adminSettings.themeHint')}</p>
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('userMenu.font')}</span>
              <select
                className="hud-field"
                value={fontPref}
                onChange={(e) => {
                  setFontPref(e.target.value)
                  setFontId(e.target.value)
                }}
              >
                {FONT_PACKS.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.name}
                  </option>
                ))}
              </select>
              <p className="text-[10px] text-text-dim">{t('adminSettings.fontHint')}</p>
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.defaultLanguage')}</span>
              <input
                className="hud-field"
                value={prefs.ui_settings?.default_language || ''}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    ui_settings: { ...p.ui_settings, default_language: e.target.value },
                  }))
                }
              />
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.itemsPerPage')}</span>
              <input
                type="number"
                className="hud-field"
                value={prefs.ui_settings?.items_per_page ?? 20}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    ui_settings: {
                      ...p.ui_settings,
                      items_per_page: Number(e.target.value) || 0,
                    },
                  }))
                }
              />
            </label>
          </div>
          <div className="flex flex-wrap gap-4 text-sm">
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.ui_settings?.auto_refresh)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    ui_settings: { ...p.ui_settings, auto_refresh: e.target.checked },
                  }))
                }
              />
              {t('adminSettings.autoRefresh')}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.feature_flags?.advanced_metrics)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    feature_flags: { ...p.feature_flags, advanced_metrics: e.target.checked },
                  }))
                }
              />
              {t('adminSettings.advancedMetrics')}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.feature_flags?.beta_features)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    feature_flags: { ...p.feature_flags, beta_features: e.target.checked },
                  }))
                }
              />
              {t('adminSettings.betaFeatures')}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.feature_flags?.experimental_ui)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    feature_flags: { ...p.feature_flags, experimental_ui: e.target.checked },
                  }))
                }
              />
              {t('adminSettings.experimentalUi')}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.notification_settings?.email_notifications)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    notification_settings: {
                      ...p.notification_settings,
                      email_notifications: e.target.checked,
                    },
                  }))
                }
              />
              {t('adminSettings.emailNotifications')}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={Boolean(prefs.notification_settings?.browser_notifications)}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    notification_settings: {
                      ...p.notification_settings,
                      browser_notifications: e.target.checked,
                    },
                  }))
                }
              />
              {t('adminSettings.browserNotifications')}
            </label>
          </div>
          <div className="grid gap-3 md:grid-cols-2">
            {(
              [
                ['email_to', 'adminSettings.emailTo'],
                ['smtp_host', 'adminSettings.smtpHost'],
                ['smtp_username', 'adminSettings.smtpUsername'],
                ['smtp_from', 'adminSettings.smtpFrom'],
              ] as const
            ).map(([key, label]) => (
              <label key={key} className="block space-y-1">
                <span className="hud-label">{t(label)}</span>
                <input
                  className="hud-field"
                  value={prefs.notification_settings?.[key] ?? ''}
                  onChange={(e) =>
                    setPrefs((p: any) => ({
                      ...p,
                      notification_settings: { ...p.notification_settings, [key]: e.target.value },
                    }))
                  }
                />
              </label>
            ))}
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.smtpPort')}</span>
              <input
                type="number"
                className="hud-field"
                value={prefs.notification_settings?.smtp_port ?? 587}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    notification_settings: {
                      ...p.notification_settings,
                      smtp_port: Number(e.target.value) || 0,
                    },
                  }))
                }
              />
            </label>
            <label className="block space-y-1">
              <span className="hud-label">{t('adminSettings.smtpPassword')}</span>
              <input
                type="password"
                className="hud-field"
                autoComplete="new-password"
                placeholder={prefs.notification_settings?.smtp_password_set ? '••••••••' : ''}
                value={prefs.notification_settings?.smtp_password ?? ''}
                onChange={(e) =>
                  setPrefs((p: any) => ({
                    ...p,
                    notification_settings: { ...p.notification_settings, smtp_password: e.target.value },
                  }))
                }
              />
            </label>
          </div>
          <Button type="button" disabled={busy || managed} onClick={() => void savePrefs()}>
            {t('adminSettings.savePreferences')}
          </Button>
        </Card>
      ) : null}
    </div>
  )
}

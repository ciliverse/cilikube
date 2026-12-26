import { ChangePreview } from '@/components/ChangePreview'
import { useTranslation } from 'react-i18next'
import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useYamlEditor } from '@/components/useYamlEditor'
import {
  FileCode2,
  Network,
  Pencil,
  Save,
  ScrollText,
  TerminalSquare,
  X,
} from 'lucide-react'
import {
  getNamespacedResource,
  metaName,
  metaNamespace,
  podContainers,
} from '@/api/resources'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { Badge, Button, Modal } from '@/components/ui'
import { RetainedYaml } from '@/components/RetainedYaml'
import { accessDenied } from '@/lib/api'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { PodReasonNote } from '@/components/PodReasonNote'
import { podStatusView } from '@/lib/podReason'
import { ResourceDeleteButton } from '@/components/ResourceDeleteButton'
import { PodLogs } from '@/components/PodLogs'
import { PodTerminal } from '@/components/PodTerminal'
import { PodPortForward } from '@/components/PodPortForward'

type Tab = 'logs' | 'exec' | 'attach' | 'yaml'

type Props = {
  pod: any | null
  open: boolean
  initialTab?: Tab
  onClose: () => void
  onDeleted?: () => void
  evidence?: { uid: string; container: string; previous: boolean }
}

export function PodWorkbench({ pod, open, initialTab = 'logs', onClose, onDeleted, evidence }: Props) {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const queryClient = useQueryClient()
  const { canMutate, canExec, checkPermission } = useAuth()
  const [tab, setTab] = useState<Tab>(initialTab)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [portForwardOpen, setPortForwardOpen] = useState(false)

  const namespace = metaNamespace(pod)
  const name = metaName(pod)
  const canWrite = canMutate('pods')
  const canRead = checkPermission('pods', 'read')
  const expectedUid = evidence?.uid || pod?.metadata?.uid

  useEffect(() => {
    if (open) {
      const next =
        (initialTab === 'exec' || initialTab === 'attach') && !canExec ? 'logs' : initialTab
      setTab(next)
      setErr('')
      setPortForwardOpen(false)
    }
  }, [open, initialTab, clusterId, namespace, name, canExec])

  const detailQ = useQuery({
    queryKey: ['pod-detail', clusterId, namespace, name, open && expectedUid],
    queryFn: () => getNamespacedResource(namespace, 'pods', name),
    refetchOnMount: 'always',
    gcTime: 0,
    retry: false,
    enabled: open && canRead && Boolean(namespace && name && name !== '-'),
  })

  const mismatched = expectedUid && detailQ.data && detailQ.data.metadata?.uid !== expectedUid
  const livePod = canRead && detailQ.isFetchedAfterMount && detailQ.isSuccess && !mismatched ? detailQ.data : null
  const containers = useMemo(() => podContainers(livePod), [livePod])

  const { editing, draft, setDraft, beginEdit, cancelEdit, saveYaml, preview, closePreview, yamlText, conflictView, canApply } =
    useYamlEditor({ clusterId, name, resource: 'pods', namespace, open, live: livePod, refresh: detailQ.refetch })

  const tabs: Array<{ id: Tab; label: string; icon: typeof ScrollText; hidden?: boolean }> = [
    { id: 'logs', label: t('release.logs'), icon: ScrollText },
    { id: 'exec', label: t('streams.exec'), icon: TerminalSquare, hidden: !canExec },
    { id: 'attach', label: t('streams.attach'), icon: TerminalSquare, hidden: !canExec },
    { id: 'yaml', label: 'YAML', icon: FileCode2 },
  ]

  const applyYaml = async (dry: boolean) => {
    setBusy(true)
    setErr('')
    try {
      if (await saveYaml(dry)) void queryClient.invalidateQueries({ queryKey: ['pods'] })
    } catch (e: any) {
      setErr(e?.message || t('resourcePages.common.operationFailed'))
    } finally {
      setBusy(false)
    }
  }

  if (open && !livePod) {
    return <Modal open escapeClose={!editing && !busy} title={name} onClose={onClose}>
      {!canRead ? <p role="alert" className="p-4 text-sm">{t('resourceList.forbidden')}</p>
        : detailQ.isError ? <ResourceQueryNotice query={detailQ} hideStale />
        : detailQ.isFetchedAfterMount && mismatched
          ? <p role="alert" className="p-4 text-sm">{t(evidence ? 'investigation.replaced' : 'resourceList.replaced')}</p>
          : <p role="status" className="p-4 text-sm">{t('common.loading')}</p>}
      {canRead && !accessDenied(detailQ.error) && editing && <RetainedYaml draft={draft} cancel={cancelEdit} />}
    </Modal>
  }
  return (
    <>
      <Modal
        open={open}
        escapeClose={!editing && !busy && !portForwardOpen && tab !== 'exec' && tab !== 'attach'}
        wide
        title={name}
        subtitle={namespace + ' · ' + t('streams.workbench')}
        onClose={onClose}
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line p-2 sm:px-4">
          <div className="flex min-w-0 flex-1 basis-full gap-1 sm:flex-none sm:basis-auto">
            {tabs
              .filter((t) => !t.hidden)
              .map((t) => (
                <button
                  key={t.id}
                  type="button"
                  aria-pressed={tab === t.id}
                  onClick={() => {
                    setTab(t.id)
                  }}
                  className={
                    tab === t.id
                      ? 'inline-flex min-h-9 flex-1 items-center justify-center gap-1 rounded border border-cyan/40 bg-cyan/15 px-1.5 py-1.5 text-xs font-semibold sm:px-3 text-cyan'
                      : 'inline-flex min-h-9 flex-1 items-center justify-center gap-1 rounded border border-transparent px-1.5 py-1.5 text-xs font-semibold sm:px-3 text-text-dim hover:border-line hover:text-text'
                  }
                >
                  <t.icon className="hidden h-3.5 w-3.5 sm:block" />
                  {t.label}
                </button>
              ))}
          </div>
          <div className="flex w-full min-w-0 flex-wrap items-center justify-end gap-2 sm:ml-auto sm:w-auto">
            <div className="mr-auto min-w-0 max-w-full break-all sm:text-right">
              <Badge tone={podStatusView(livePod).tone}>{podStatusView(livePod).label}</Badge>
              <div className="hidden lg:block"><PodReasonNote pod={livePod} /></div>
            </div>
            {canExec ? (
              <Button
                variant="outline"
                className="px-3 py-1.5 text-xs"
                type="button"
                onClick={() => setPortForwardOpen(true)}
              >
                <Network className="h-3.5 w-3.5" />
                {t('streams.portForward')}
              </Button>
            ) : null}
            <ResourceDeleteButton resource="pods" name={name} namespace={namespace} metadata={livePod?.metadata}
              disabled={busy || editing} onError={setErr} refresh={detailQ.refetch}
              onDeleted={onDeleted ?? onClose} />
          </div>
        </div>
        {err ? (
          <div role="alert" className="border-b border-danger/30 bg-danger/10 px-4 py-2 text-sm text-danger">{err}</div>
        ) : null}
        {tab === 'logs' ? (
          <PodLogs key={livePod?.metadata?.uid} evidence={evidence} uid={livePod?.metadata?.uid} namespace={namespace} podName={name} containers={containers} />
        ) : null}
        {tab === 'exec' && canExec ? (
          <PodTerminal namespace={namespace} podName={name} containers={containers} mode="exec" />
        ) : null}
        {tab === 'attach' && canExec ? (
          <PodTerminal namespace={namespace} podName={name} containers={containers} mode="attach" />
        ) : null}
        {tab === 'yaml' ? (
          <div className="flex h-[min(62vh,70dvh)] min-h-[240px] flex-col sm:min-h-[360px]">
            <div className="flex flex-wrap justify-end gap-2 border-b border-line px-4 py-2">
              <Button
                variant="outline"
                className="px-3 py-1.5 text-xs"
                type="button"
                onClick={() => void navigator.clipboard.writeText(editing ? draft : yamlText)}
              >
                {t('common.copy')}
              </Button>
              {canWrite ? (
                editing ? (
                  <>
                    <Button
                      variant="ghost"
                      className="px-3 py-1.5 text-xs"
                      type="button"
                      onClick={() => {
                        cancelEdit()
                      }}
                    >
                      <X className="h-3.5 w-3.5" />
                      {t('common.cancel')}
                    </Button>
                    <Button
                      variant="primary"
                      className="px-3 py-1.5 text-xs"
                      type="button"
                      disabled={busy || !canApply}
                      onClick={() => void applyYaml(true)}
                    >
                      <Save className="h-3.5 w-3.5" />
                      {t('release.preview')}
                    </Button>
                  </>
                ) : (
                  <Button
                    variant="outline"
                    className="px-3 py-1.5 text-xs"
                    type="button"
                    disabled={!detailQ.isSuccess || busy}
                    onClick={() => { setErr(''); beginEdit() }}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                    {t('common.edit')}
                  </Button>
                )
              ) : null}
            </div>
            {conflictView}
            {editing ? (
              <textarea
                autoFocus
                aria-label="YAML"
                className="m-0 min-h-0 flex-1 resize-none border-0 term-surface px-4 py-3 font-mono text-[12px] leading-5 outline-none"
                disabled={busy}
                value={draft}
                spellCheck={false}
                onChange={(e) => setDraft(e.target.value)}
              />
            ) : (
              <pre className="m-0 min-h-0 flex-1 overflow-auto term-surface px-4 py-3 font-mono text-[12px] leading-5 whitespace-pre">
                {yamlText}
              </pre>
            )}
          </div>
        ) : null}
      </Modal>

      <PodPortForward
        open={portForwardOpen}
        namespace={namespace}
        podName={name}
        onClose={() => setPortForwardOpen(false)}
      />

      <ChangePreview result={canWrite ? preview : undefined} target={[clusterId, namespace, 'pods', name].filter(Boolean).join(' / ')}
        busy={busy} onClose={closePreview} onConfirm={() => void applyYaml(false)} />
    </>
  )
}

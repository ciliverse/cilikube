import { useRef, useState } from 'react'
import { diagnosisLink } from '@/lib/claimDiagnosis'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ResourceName } from '@/components/ResourceName'
import { Bot, Network, RefreshCw, ScrollText, TerminalSquare } from 'lucide-react'
import { Badge, Button } from '@/components/ui'
import { ageCell, createdCell } from '@/components/resourceTimeColumns'
import { ResourceListPage } from '@/components/ResourceListPage'
import { podMetricsKey } from '@/hooks/usePodMetricsMap'
import { podMetricColumns } from '@/components/podMetricColumns'
import { PodWorkbench } from '@/components/PodWorkbench'
import { PodPortForward } from '@/components/PodPortForward'
import { ResourceYamlModal } from '@/components/ResourceYamlModal'
import { ScaleDialog } from '@/components/ScaleDialog'
import { YamlActionButton } from '@/components/YamlActionButton'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import {
  getNamespacedResource,
  metaName,
  metaNamespace,
  updateNamespacedResource,
} from '@/api/resources'
import { apiPatch, getClusterId, getToken } from '@/lib/api'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'
import { useYamlModal } from '@/hooks/useYamlModal'
import { buildInvestigateHref } from '@/lib/aiInvestigate'
import { PodReasonNote } from '@/components/PodReasonNote'
import { podStatusView } from '@/lib/podReason'
import { ServiceTypeControl } from '@/components/ServiceTypeControl'

function ReadyBadge({ ok, okText = 'Ready', badText = 'NotReady' }: { ok: boolean; okText?: string; badText?: string }) {
  return <Badge tone={ok ? 'ok' : 'danger'}>{ok ? okText : badText}</Badge>
}

export function NamespacesPage() {
  const { yamlButton, yamlModal } = useYamlModal('namespaces', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.namespaces"
      subtitleKey="resourcePages.namespaces.subtitle"
      resourceKey="namespaces"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="namespaces" item={item} namespaced={false} />,
        },
        {
          key: 'status',
          headerKey: 'common.status',
          render: (item) => <Badge tone="accent">{item.status?.phase || '-'}</Badge>,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function PodsPage() {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { canExec } = useAuth()
  const [target, setTarget] = useState<any | null>(null)
  const [tab, setTab] = useState<'logs' | 'exec' | 'attach' | 'yaml'>('logs')
  const [pfTarget, setPfTarget] = useState<any | null>(null)

  return (
    <>
      <ResourceListPage
        titleKey="nav.pods"
        namespaced
        resourceKey="pods"
        pinFirstColumn
        columns={(metrics) => [
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="pods" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'status',
            headerKey: 'common.status',
            render: (item) => {
              const view = podStatusView(item)
              return (
                <div>
                  <Badge tone={view.tone}>{view.label}</Badge>
                  <PodReasonNote pod={item} />
                </div>
              )
            },
          },
          ...podMetricColumns(
            (item) => metrics.map.get(podMetricsKey(metaNamespace(item), metaName(item))),
            t,
          ),
          {
            key: 'restarts',
            headerKey: 'resourceColumns.restarts',
            render: (item) =>
              (item.status?.containerStatuses || []).reduce(
                (sum: number, c: any) => sum + (c.restartCount || 0),
                0,
              ),
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => (
          <div className="flex items-center gap-1">
            <Link
              to={buildInvestigateHref({
                clusterId, uid: item.metadata?.uid,
                kind: 'Pod',
                name: metaName(item),
                namespace: metaNamespace(item),
                resource: 'pods',
              })}
              className="inline-flex items-center rounded px-2 py-1 text-cyan hover:bg-cyan/10"
              title={t('ai.investigate')} aria-label={t('ai.investigate')}
            >
              <Bot className="h-3.5 w-3.5" />
            </Link>
            <Button
              variant="ghost"
              className="px-2 py-1"
              title={t('release.logs')} aria-label={t('release.logs')}
              type="button"
              onClick={() => {
                setTab('logs')
                setTarget(item)
              }}
            >
              <ScrollText className="h-3.5 w-3.5" />
            </Button>
            {canExec ? (
              <>
                <Button
                  variant="ghost"
                  className="px-2 py-1"
                  title={t('release.terminal')} aria-label={t('release.terminal')}
                  type="button"
                  onClick={() => {
                    setTab('exec')
                    setTarget(item)
                  }}
                >
                  <TerminalSquare className="h-3.5 w-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  className="px-2 py-1"
                  title={t('resourceList.forward')} aria-label={t('resourceList.forward')}
                  type="button"
                  onClick={() => setPfTarget(item)}
                >
                  <Network className="h-3.5 w-3.5" />
                </Button>
              </>
            ) : null}
            <YamlActionButton
              resource="pods"
              onClick={() => {
                setTab('yaml')
                setTarget(item)
              }}
            />
          </div>
        )}
      />
      <PodWorkbench
        open={Boolean(target)}
        pod={target}
        initialTab={tab}
        onClose={() => setTarget(null)}
      />
      <PodPortForward
        open={Boolean(pfTarget)}
        namespace={metaNamespace(pfTarget)}
        podName={metaName(pfTarget)}
        onClose={() => setPfTarget(null)}
      />
    </>
  )
}

export function DeploymentsPage() {
  const { clusterId } = useCluster()
  const { t } = useTranslation()
  const { canMutate } = useAuth()
  const [yamlTarget, setYamlTarget] = useState<any | null>(null)
  const [scaleTarget, setScaleTarget] = useState<any | null>(null)
  const [restartTarget, setRestartTarget] = useState<any | null>(null)
  const [scaleBusy, setScaleBusy] = useState(false)
  const [scaleErr, setScaleErr] = useState('')
  const refetchRef = useRef<(() => void) | null>(null)

  return (
    <>
      <ResourceListPage
        titleKey="nav.deployments"
        namespaced
        resourceKey="deployments"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="deployments" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'ready',
            headerKey: 'resourceColumns.ready',
            render: (item) => {
              const ready = item.status?.readyReplicas ?? 0
              const desired = item.spec?.replicas ?? 0
              return (
                <span className="font-mono text-xs">
                  {ready}/{desired}
                </span>
              )
            },
          },
          {
            key: 'up_to_date',
            headerKey: 'resourceColumns.upToDate',
            render: (item) => item.status?.updatedReplicas ?? 0,
          },
          {
            key: 'available',
            headerKey: 'resourceColumns.available',
            render: (item) => item.status?.availableReplicas ?? 0,
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item, { refetch }) => (
          <div className="flex items-center gap-1">
            <Link
              to={buildInvestigateHref({
                clusterId, uid: item.metadata?.uid,
                kind: 'Deployment',
                name: metaName(item),
                namespace: metaNamespace(item),
                resource: 'deployments',
              })}
              className="inline-flex items-center rounded px-2 py-1 text-cyan hover:bg-cyan/10"
              title={t('ai.investigate')} aria-label={t('ai.investigate')}
            >
              <Bot className="h-3.5 w-3.5" />
            </Link>
            {canMutate('deployments') ? (
              <>
                <Button
                  variant="ghost"
                  className="px-2 py-1 text-xs"
                  type="button"
                  title={t('resourcePages.common.scale')}
                  onClick={() => {
                    refetchRef.current = refetch
                    setScaleErr('')
                    setScaleTarget(item)
                  }}
                >
                  {t('resourcePages.common.scale')}
                </Button>
                <Button
                  variant="ghost"
                  className="px-2 py-1"
                  type="button"
                  title={t('resourcePages.common.restart')}
                  onClick={() => {
                    refetchRef.current = refetch
                    setRestartTarget(item)
                  }}
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                </Button>
              </>
            ) : null}
            <YamlActionButton resource="deployments" onClick={() => setYamlTarget(item)} />
          </div>
        )}
      />
      <ResourceYamlModal
        open={Boolean(yamlTarget)}
        item={yamlTarget}
        resource="deployments"
        onClose={() => setYamlTarget(null)}
      />
      <ScaleDialog
        open={Boolean(scaleTarget)}
        resourceName={`${metaNamespace(scaleTarget)}/${metaName(scaleTarget)}`}
        current={scaleTarget?.spec?.replicas ?? 0}
        busy={scaleBusy}
        onClose={() => setScaleTarget(null)}
        onConfirm={async (replicas) => {
          setScaleBusy(true)
          setScaleErr('')
          try {
            await apiPatch(
              `/api/v1/namespaces/${metaNamespace(scaleTarget)}/deployments/${metaName(scaleTarget)}`,
              { spec: { replicas } },
            )
            refetchRef.current?.()
            setScaleTarget(null)
          } catch (e: any) {
            setScaleErr(e?.message || t('resourcePages.common.scaleFailed'))
          } finally {
            setScaleBusy(false)
          }
        }}
      />
      <ConfirmDialog
        open={Boolean(restartTarget)}
        title={t('resourcePages.deployments.restartTitle')}
        danger={false}
        confirmLabel={t('resourcePages.common.restart')}
        busy={scaleBusy}
        description={t('resourcePages.common.restartConfirm', {
          target: `${metaNamespace(restartTarget)}/${metaName(restartTarget)}`,
        })}
        onClose={() => setRestartTarget(null)}
        onConfirm={async () => {
          setScaleBusy(true)
          try {
            const ns = metaNamespace(restartTarget)
            const name = metaName(restartTarget)
            const live = await getNamespacedResource(ns, 'deployments', name)
            const clone = structuredClone(live)
            clone.spec.template.metadata = clone.spec.template.metadata || {}
            clone.spec.template.metadata.annotations = {
              ...(clone.spec.template.metadata.annotations || {}),
              'cilikube.io/restartedAt': new Date().toISOString(),
            }
            await updateNamespacedResource(ns, 'deployments', name, clone)
            refetchRef.current?.()
            setRestartTarget(null)
          } catch (e: any) {
            setScaleErr(e?.message || t('resourcePages.common.restartFailed'))
            setRestartTarget(null)
          } finally {
            setScaleBusy(false)
          }
        }}
      />
      <ConfirmDialog
        open={Boolean(scaleErr)}
        title={t('resourcePages.common.operationFailed')}
        danger={false}
        confirmLabel={t('common.confirm')}
        description={scaleErr}
        onClose={() => setScaleErr('')}
        onConfirm={() => setScaleErr('')}
      />
    </>
  )
}

export function StatefulSetsPage() {
  const { t } = useTranslation()
  const { canMutate } = useAuth()
  const { yamlButton, yamlModal } = useYamlModal('statefulsets', true)
  const [scaleTarget, setScaleTarget] = useState<any | null>(null)
  const [restartTarget, setRestartTarget] = useState<any | null>(null)
  const [scaleBusy, setScaleBusy] = useState(false)
  const [scaleErr, setScaleErr] = useState('')
  const refetchRef = useRef<(() => void) | null>(null)

  return (
    <>
      <ResourceListPage
        titleKey="nav.statefulsets"
        namespaced
        resourceKey="statefulsets"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="statefulsets" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'ready',
            headerKey: 'resourceColumns.ready',
            render: (item) => (
              <span className="font-mono text-xs">
                {item.status?.readyReplicas ?? 0}/{item.spec?.replicas ?? 0}
              </span>
            ),
          },
          {
            key: 'service',
            headerKey: 'resourceColumns.service',
            render: (item) => item.spec?.serviceName || '-',
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item, { refetch }) => (
          <div className="flex items-center gap-1">
            {canMutate('statefulsets') ? (
              <>
                <Button
                  variant="ghost"
                  className="px-2 py-1 text-xs"
                  type="button"
                  title={t('resourcePages.common.scale')}
                  onClick={() => {
                    refetchRef.current = refetch
                    setScaleTarget(item)
                  }}
                >
                  {t('resourcePages.common.scale')}
                </Button>
                <Button
                  variant="ghost"
                  className="px-2 py-1"
                  type="button"
                  title={t('resourcePages.common.restart')}
                  onClick={() => {
                    refetchRef.current = refetch
                    setRestartTarget(item)
                  }}
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                </Button>
              </>
            ) : null}
            {yamlButton(item)}
          </div>
        )}
      />
      {yamlModal}
      <ScaleDialog
        open={Boolean(scaleTarget)}
        resourceName={`${metaNamespace(scaleTarget)}/${metaName(scaleTarget)}`}
        current={scaleTarget?.spec?.replicas ?? 0}
        busy={scaleBusy}
        onClose={() => setScaleTarget(null)}
        onConfirm={async (replicas) => {
          setScaleBusy(true)
          setScaleErr('')
          try {
            await apiPatch(
              `/api/v1/namespaces/${metaNamespace(scaleTarget)}/statefulsets/${metaName(scaleTarget)}`,
              { spec: { replicas } },
            )
            refetchRef.current?.()
            setScaleTarget(null)
          } catch (e: any) {
            setScaleErr(e?.message || t('resourcePages.common.scaleFailed'))
          } finally {
            setScaleBusy(false)
          }
        }}
      />
      <ConfirmDialog
        open={Boolean(restartTarget)}
        title={t('resourcePages.statefulsets.restartTitle')}
        danger={false}
        confirmLabel={t('resourcePages.common.restart')}
        busy={scaleBusy}
        description={t('resourcePages.common.restartConfirm', {
          target: `${metaNamespace(restartTarget)}/${metaName(restartTarget)}`,
        })}
        onClose={() => setRestartTarget(null)}
        onConfirm={async () => {
          setScaleBusy(true)
          try {
            const ns = metaNamespace(restartTarget)
            const name = metaName(restartTarget)
            const live = await getNamespacedResource(ns, 'statefulsets', name)
            const clone = structuredClone(live)
            clone.spec.template.metadata = clone.spec.template.metadata || {}
            clone.spec.template.metadata.annotations = {
              ...(clone.spec.template.metadata.annotations || {}),
              'cilikube.io/restartedAt': new Date().toISOString(),
            }
            await updateNamespacedResource(ns, 'statefulsets', name, clone)
            refetchRef.current?.()
            setRestartTarget(null)
          } catch (e: any) {
            setScaleErr(e?.message || t('resourcePages.common.restartFailed'))
            setRestartTarget(null)
          } finally {
            setScaleBusy(false)
          }
        }}
      />
      <ConfirmDialog
        open={Boolean(scaleErr)}
        title={t('resourcePages.common.operationFailed')}
        danger={false}
        confirmLabel={t('common.confirm')}
        description={scaleErr}
        onClose={() => setScaleErr('')}
        onConfirm={() => setScaleErr('')}
      />
    </>
  )
}

export function DaemonSetsPage() {
  const { yamlButton, yamlModal } = useYamlModal('daemonsets', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.daemonsets"
      namespaced
      resourceKey="daemonsets"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="daemonsets" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'ready',
          headerKey: 'resourceColumns.ready',
          render: (item) => (
            <span className="font-mono text-xs">
              {item.status?.numberReady ?? 0}/{item.status?.desiredNumberScheduled ?? 0}
            </span>
          ),
        },
        {
          key: 'updated',
          headerKey: 'resourceColumns.updated',
          render: (item) => item.status?.updatedNumberScheduled ?? 0,
        },
        {
          key: 'available',
          headerKey: 'resourceColumns.available',
          render: (item) => item.status?.numberAvailable ?? 0,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function JobsPage() {
  const { yamlButton, yamlModal } = useYamlModal('jobs', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.jobs"
      namespaced
      resourceKey="jobs"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="jobs" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'completions',
          headerKey: 'resourceColumns.completions',
          render: (item) => (
            <span className="font-mono text-xs">
              {item.status?.succeeded ?? 0}/{item.spec?.completions ?? 1}
            </span>
          ),
        },
        {
          key: 'duration',
          headerKey: 'resourceColumns.active',
          render: (item) => item.status?.active ?? 0,
        },
        {
          key: 'failed',
          headerKey: 'resourceColumns.failed',
          render: (item) => item.status?.failed ?? 0,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function CronJobsPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('cronjobs', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.cronjobs"
      namespaced
      resourceKey="cronjobs"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="cronjobs" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'schedule',
          header: t('delivery.schedule'),
          render: (item) => <span className="font-mono text-xs">{item.spec?.schedule || '-'}</span>,
        },
        {
          key: 'zone', header: t('delivery.timeZone'), render: item => item.spec?.timeZone || t('delivery.zone'),
        },
        { key: 'concurrency', header: t('delivery.policyName'), render: item => item.spec?.concurrencyPolicy },
        {
          key: 'suspend',
          header: t('delivery.paused'),
          render: (item) => (
            <Badge tone={item.spec?.suspend ? 'warn' : 'ok'}>
              {item.spec?.suspend ? t('common.yes') : t('common.no')}
            </Badge>
          ),
        },
        {
          key: 'last',
          header: t('delivery.last'),
          render: (item) =>
            item.status?.lastScheduleTime ? (
              <span className="inline-flex flex-col">
                {ageCell({ metadata: { creationTimestamp: item.status.lastScheduleTime } })}
                {createdCell({ metadata: { creationTimestamp: item.status.lastScheduleTime } })}
              </span>
            ) : (
              '-'
            ),
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function NetworkPoliciesPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('networkpolicies', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.networkpolicies"
      namespaced
      resourceKey="networkpolicies"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="networkpolicies" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'podSelector',
          headerKey: 'resourceColumns.podSelector',
          render: (item) => {
            const labels = item.spec?.podSelector?.matchLabels || {}
            const entries = Object.entries(labels)
            return entries.length
              ? entries.map(([k, v]) => `${k}=${v}`).join(', ')
              : t('resourcePages.networkpolicies.allPods')
          },
        },
        {
          key: 'policy',
          headerKey: 'resourceColumns.policyTypes',
          render: (item) => (item.spec?.policyTypes || []).join(', ') || '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function ServiceAccountsPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('serviceaccounts', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.serviceaccounts"
      namespaced
      resourceKey="serviceaccounts"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="serviceaccounts" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'secrets',
          headerKey: 'resourceColumns.secrets',
          render: (item) => (item.secrets || []).length,
        },
        {
          key: 'automount',
          headerKey: 'resourceColumns.automount',
          render: (item) =>
            item.automountServiceAccountToken === false ? (
              <Badge tone="warn">{t('resourcePages.common.off')}</Badge>
            ) : (
              <Badge tone="ok">{t('resourcePages.common.on')}</Badge>
            ),
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function ServicesPage() {
  const { t } = useTranslation()
  const { canEdit } = useAuth()
  const { yamlButton, yamlModal } = useYamlModal('services', true)
  const openService = (item: any, port: number) => {
    const ns = metaNamespace(item)
    const name = metaName(item)
    const token = getToken() || ''
    const clusterId = getClusterId()
    const prefix = `/api/v1/namespaces/${encodeURIComponent(ns)}/services/${encodeURIComponent(name)}/proxy`
    document.cookie = `cilikube_proxy=${encodeURIComponent(token)}; Path=${prefix}; SameSite=Lax`
    document.cookie = `cilikube_proxy_cluster=${encodeURIComponent(clusterId)}; Path=${prefix}; SameSite=Lax`
    document.cookie = `cilikube_proxy_port=${encodeURIComponent(String(port))}; Path=${prefix}; SameSite=Lax`
    window.open(`${prefix}/?port=${port}`, '_blank', 'noopener')
  }
  return (
    <>
    <p className="mb-3 text-xs text-text-dim">{t('shell.openServiceHint')}</p>
    <ResourceListPage
      titleKey="nav.services"
      namespaced
      resourceKey="services"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="services" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'type',
          headerKey: 'resourceColumns.type',
          render: (item) => <ServiceTypeControl item={item} />,
        },
        {
          key: 'clusterip',
          headerKey: 'resourceColumns.clusterIP',
          render: (item) => <span className="font-mono text-xs">{item.spec?.clusterIP || '-'}</span>,
        },
        {
          key: 'ports',
          headerKey: 'resourceColumns.ports',
          render: (item) =>
            (item.spec?.ports || [])
              .map((p: any) => `${p.port}${p.nodePort ? `:${p.nodePort}` : ''}/${p.protocol || 'TCP'}`)
              .join(', ') || '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => (
        <div className="flex items-center gap-1">
          <Link className="px-2 py-1 text-xs text-cyan hover:underline"
            to={`/topology/service/${metaNamespace(item)}/${metaName(item)}`}>
            {t('diagnose.open')}
          </Link>
          {canEdit ? (
            <ServiceOpenButton item={item} label={t('shell.openService')} onOpen={openService} />
          ) : null}
          {yamlButton(item)}
        </div>
      )}
    />
    {yamlModal}
    </>
  )

}

function ServiceOpenButton({
  item,
  label,
  onOpen,
}: {
  item: any
  label: string
  onOpen: (item: any, port: number) => void
}) {
  const ports = (item.spec?.ports || [])
    .map((p: any) => Number(p.port))
    .filter((p: number) => Number.isFinite(p) && p > 0)
  const [port, setPort] = useState(ports[0] || 80)
  return (
    <span className="inline-flex items-center gap-1">
      {ports.length > 1 ? (
        <select
          className="hud-field px-1 py-1 text-xs"
          value={port}
          aria-label={label}
          onChange={(e) => setPort(Number(e.target.value))}
        >
          {ports.map((p: number) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      ) : null}
      <Button variant="ghost" className="px-2 py-1" type="button" onClick={() => onOpen(item, port)}>
        {label}
      </Button>
    </span>
  )
}

export function IngressPage() {
  const { yamlButton, yamlModal } = useYamlModal('ingresses', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.ingress"
      namespaced
      resourceKey="ingresses"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="ingresses" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'class',
          headerKey: 'resourceColumns.class',
          render: (item) => item.spec?.ingressClassName || item.metadata?.annotations?.['kubernetes.io/ingress.class'] || '-',
        },
        {
          key: 'hosts',
          headerKey: 'resourceColumns.hosts',
          render: (item) =>
            (item.spec?.rules || []).map((r: any) => r.host).filter(Boolean).join(', ') || '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function GatewayClassesPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('gatewayclasses', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.gatewayclasses"
      resourceKey="gatewayclasses"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="gatewayclasses" item={item} namespaced={false} />,
        },
        {
          key: 'controller',
          headerKey: 'resourceColumns.controller',
          render: (item) => (
            <span className="font-mono text-xs">{item.spec?.controllerName || '-'}</span>
          ),
        },
        {
          key: 'accepted',
          headerKey: 'resourceColumns.accepted',
          render: (item) => {
            const cond = (item.status?.conditions || []).find((c: any) => c.type === 'Accepted')
            const ok = cond?.status === 'True'
            return (
              <ReadyBadge
                ok={ok}
                okText={t('common.yes')}
                badText={cond ? t('common.no') : '-'}
              />
            )
          },
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )
}

export function GatewaysPage() {
  const { yamlButton, yamlModal } = useYamlModal('gateways', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.gateways"
      namespaced
      resourceKey="gateways"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="gateways" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'class',
          headerKey: 'resourceColumns.class',
          render: (item) => item.spec?.gatewayClassName || '-',
        },
        {
          key: 'listeners',
          headerKey: 'resourceColumns.listeners',
          render: (item) =>
            (item.spec?.listeners || [])
              .map((l: any) => `${l.name}:${l.port}/${l.protocol}`)
              .join(', ') || '-',
        },
        {
          key: 'addresses',
          headerKey: 'resourceColumns.addresses',
          render: (item) =>
            (item.status?.addresses || []).map((a: any) => a.value).filter(Boolean).join(', ') ||
            '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )
}

export function HTTPRoutesPage() {
  const { yamlButton, yamlModal } = useYamlModal('httproutes', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.httproutes"
      namespaced
      resourceKey="httproutes"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="httproutes" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'hostnames',
          headerKey: 'resourceColumns.hostnames',
          render: (item) => (item.spec?.hostnames || []).join(', ') || '-',
        },
        {
          key: 'parents',
          headerKey: 'resourceColumns.parents',
          render: (item) =>
            (item.spec?.parentRefs || [])
              .map((p: any) => (p.namespace ? `${p.namespace}/` : '') + p.name)
              .join(', ') || '-',
        },
        {
          key: 'backends',
          headerKey: 'resourceColumns.backends',
          render: (item) => {
            const refs = (item.spec?.rules || []).flatMap((r: any) => r.backendRefs || [])
            return (
              refs
                .map((b: any) => `${b.name}${b.port != null ? `:${b.port}` : ''}`)
                .join(', ') || '-'
            )
          },
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )
}

export function ConfigMapsPage() {
  const { yamlButton, yamlModal } = useYamlModal('configmaps', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.configmaps"
      namespaced
      resourceKey="configmaps"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="configmaps" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'keys',
          headerKey: 'resourceColumns.dataKeys',
          render: (item) => Object.keys(item.data || {}).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function SecretsPage() {
  const { t } = useTranslation()
  const { checkPermission } = useAuth()
  const { yamlButton, yamlModal } = useYamlModal('secrets', true)
  if (!checkPermission('secrets', 'read')) {
    return (
      <div className="rounded border border-warn/40 bg-warn/10 px-5 py-8 text-sm text-warn">
        {t('resourcePages.secrets.restricted')}
      </div>
    )
  }
  return (
    <>
    <ResourceListPage
      titleKey="nav.secrets"
      namespaced
      resourceKey="secrets"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="secrets" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'type',
          headerKey: 'resourceColumns.type',
          render: (item) => <span className="font-mono text-xs">{item.type || '-'}</span>,
        },
        {
          key: 'keys',
          headerKey: 'resourceColumns.dataKeys',
          render: (item) => Object.keys(item.data || {}).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function PVPage() {
  const { yamlButton, yamlModal } = useYamlModal('persistentvolumes', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.pv"
      resourceKey="persistentvolumes"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="persistentvolumes" item={item} namespaced={false} />,
        },
        {
          key: 'capacity',
          headerKey: 'resourceColumns.capacity',
          render: (item) => item.spec?.capacity?.storage || '-',
        },
        {
          key: 'access',
          headerKey: 'resourceColumns.access',
          render: (item) => (item.spec?.accessModes || []).join(', ') || '-',
        },
        {
          key: 'status',
          headerKey: 'common.status',
          render: (item) => <Badge tone="accent">{item.status?.phase || '-'}</Badge>,
        },
        {
          key: 'claim',
          headerKey: 'resourceColumns.claim',
          render: (item) =>
            item.spec?.claimRef
              ? `${item.spec.claimRef.namespace}/${item.spec.claimRef.name}`
              : '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function PVCPage() {
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { yamlButton, yamlModal } = useYamlModal('persistentvolumeclaims', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.pvc"
      namespaced
      resourceKey="persistentvolumeclaims"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="persistentvolumeclaims" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'status',
          headerKey: 'common.status',
          render: (item) => {
            const phase = item.status?.phase || '-'
            return <Badge tone={phase === 'Bound' ? 'ok' : 'warn'}>{phase}</Badge>
          },
        },
        {
          key: 'volume',
          headerKey: 'resourceColumns.volume',
          render: (item) => item.spec?.volumeName || '-',
        },
        {
          key: 'capacity',
          headerKey: 'resourceColumns.capacity',
          render: (item) => item.status?.capacity?.storage || item.spec?.resources?.requests?.storage || '-',
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => {
        const href = diagnosisLink(clusterId, metaNamespace(item), metaName(item), item.metadata?.uid)
        return <div className="flex items-center gap-2">
          {href && <Link className="whitespace-nowrap text-xs text-cyan hover:underline" to={href}>{t('claim.action')}</Link>}
          {yamlButton(item)}
        </div>
      }}
    />
    {yamlModal}
    </>
  )

}

export function StorageClassPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('storageclasses', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.storageclass"
      resourceKey="storageclasses"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="storageclasses" item={item} namespaced={false} />,
        },
        {
          key: 'provisioner',
          headerKey: 'resourceColumns.provisioner',
          render: (item) => <span className="font-mono text-xs">{item.provisioner || '-'}</span>,
        },
        {
          key: 'reclaim',
          headerKey: 'resourceColumns.reclaim',
          render: (item) => item.reclaimPolicy || '-',
        },
        {
          key: 'binding',
          headerKey: 'resourceColumns.binding',
          render: (item) => item.volumeBindingMode || '-',
        },
        {
          key: 'default',
          headerKey: 'resourceColumns.default',
          render: (item) =>
            item.metadata?.annotations?.['storageclass.kubernetes.io/is-default-class'] === 'true' ? (
              <ReadyBadge ok okText={t('common.yes')} badText={t('common.no')} />
            ) : (
              <Badge tone="neutral">{t('common.no')}</Badge>
            ),
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function RolesPage() {
  const { yamlButton, yamlModal } = useYamlModal('roles', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.roles"
      namespaced
      resourceKey="roles"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="roles" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'rules',
          headerKey: 'resourceColumns.rules',
          render: (item) => (item.rules || []).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function RoleBindingsPage() {
  const { yamlButton, yamlModal } = useYamlModal('rolebindings', true)
  return (
    <>
    <ResourceListPage
      titleKey="nav.rolebindings"
      namespaced
      resourceKey="rolebindings"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="rolebindings" item={item} />,
        },
        { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
        {
          key: 'role',
          headerKey: 'resourceColumns.role',
          render: (item) =>
            item.roleRef
              ? `${item.roleRef.kind}/${item.roleRef.name}`
              : '-',
        },
        {
          key: 'subjects',
          headerKey: 'resourceColumns.subjects',
          render: (item) => (item.subjects || []).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function ClusterRolesPage() {
  const { yamlButton, yamlModal } = useYamlModal('clusterroles', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.clusterroles"
      resourceKey="clusterroles"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="clusterroles" item={item} namespaced={false} />,
        },
        {
          key: 'rules',
          headerKey: 'resourceColumns.rules',
          render: (item) => (item.rules || []).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function ClusterRoleBindingsPage() {
  const { yamlButton, yamlModal } = useYamlModal('clusterrolebindings', false)
  return (
    <>
    <ResourceListPage
      titleKey="nav.clusterrolebindings"
      resourceKey="clusterrolebindings"
      columns={[
        {
          key: 'name',
          headerKey: 'common.name',
          render: (item) => <ResourceName resource="clusterrolebindings" item={item} namespaced={false} />,
        },
        {
          key: 'role',
          headerKey: 'resourceColumns.role',
          render: (item) =>
            item.roleRef
              ? `${item.roleRef.kind}/${item.roleRef.name}`
              : '-',
        },
        {
          key: 'subjects',
          headerKey: 'resourceColumns.subjects',
          render: (item) => (item.subjects || []).length,
        },
        { key: 'age', headerKey: 'common.age', render: ageCell },
        { key: 'created', headerKey: 'common.created', render: createdCell },
      ]}
      actions={(item) => yamlButton(item)}
    />
    {yamlModal}
    </>
  )

}

export function HPAPage() {
  const { yamlButton, yamlModal } = useYamlModal('horizontalpodautoscalers', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.hpa"
        namespaced
        resourceKey="horizontalpodautoscalers"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="horizontalpodautoscalers" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'target',
            headerKey: 'resourceColumns.target',
            render: (item) =>
              item.spec?.scaleTargetRef
                ? `${item.spec.scaleTargetRef.kind}/${item.spec.scaleTargetRef.name}`
                : '-',
          },
          {
            key: 'min',
            headerKey: 'resourceColumns.min',
            render: (item) => item.spec?.minReplicas ?? '-',
          },
          {
            key: 'max',
            headerKey: 'resourceColumns.max',
            render: (item) => item.spec?.maxReplicas ?? '-',
          },
          {
            key: 'current',
            headerKey: 'resourceColumns.current',
            render: (item) => item.status?.currentReplicas ?? '-',
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function PDBPage() {
  const { yamlButton, yamlModal } = useYamlModal('poddisruptionbudgets', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.pdb"
        namespaced
        resourceKey="poddisruptionbudgets"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="poddisruptionbudgets" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'min',
            headerKey: 'resourceColumns.minAvailable',
            render: (item) =>
              item.spec?.minAvailable != null ? String(item.spec.minAvailable) : '-',
          },
          {
            key: 'max',
            headerKey: 'resourceColumns.maxUnavailable',
            render: (item) =>
              item.spec?.maxUnavailable != null ? String(item.spec.maxUnavailable) : '-',
          },
          {
            key: 'allowed',
            headerKey: 'resourceColumns.allowedDisruptions',
            render: (item) => item.status?.disruptionsAllowed ?? '-',
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function ResourceQuotasPage() {
  const { yamlButton, yamlModal } = useYamlModal('resourcequotas', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.resourcequotas"
        namespaced
        resourceKey="resourcequotas"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="resourcequotas" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'hard',
            headerKey: 'resourceColumns.hardLimits',
            render: (item) => Object.keys(item.status?.hard || item.spec?.hard || {}).length,
          },
          {
            key: 'used',
            headerKey: 'resourceColumns.usedKeys',
            render: (item) => Object.keys(item.status?.used || {}).length,
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function LimitRangesPage() {
  const { yamlButton, yamlModal } = useYamlModal('limitranges', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.limitranges"
        namespaced
        resourceKey="limitranges"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="limitranges" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'limits',
            headerKey: 'resourceColumns.limits',
            render: (item) => (item.spec?.limits || []).length,
          },
          {
            key: 'types',
            headerKey: 'resourceColumns.types',
            render: (item) =>
              (item.spec?.limits || [])
                .map((l: any) => l.type)
                .filter(Boolean)
                .join(', ') || '-',
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

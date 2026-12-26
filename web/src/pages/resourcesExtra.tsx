import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ResourceName } from '@/components/ResourceName'
import { Badge } from '@/components/ui'
import { AgeCell } from '@/components/AgeCell'
import { ageCell, createdCell } from '@/components/resourceTimeColumns'
import { ResourceListPage } from '@/components/ResourceListPage'
import { metaNamespace } from '@/api/resources'
import { useYamlModal } from '@/hooks/useYamlModal'

/** Cell for a list of strings that can get long — truncate with a full-value tooltip. */
function listCell(values: unknown[], max = 3) {
  const items = (values || []).filter(Boolean).map(String)
  if (!items.length) return '-'
  const shown = items.slice(0, max).join(', ')
  const rest = items.length - max
  return (
    <span className="font-mono text-xs" title={items.join(', ')}>
      {shown}
      {rest > 0 ? ` +${rest}` : ''}
    </span>
  )
}

function ownerCell(item: any) {
  const owner = (item?.metadata?.ownerReferences || [])[0]
  if (!owner) return '-'
  return (
    <span className="font-mono text-xs" title={`${owner.kind}/${owner.name}`}>
      {owner.kind}/{owner.name}
    </span>
  )
}

// --- Workloads ---

export function ReplicaSetsPage() {
  const { yamlButton, yamlModal } = useYamlModal('replicasets', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.replicasets"
        namespaced
        resourceKey="replicasets"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="replicasets" item={item} /> },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'ready',
            headerKey: 'resourceColumns.ready',
            render: (item) => {
              const desired = item.spec?.replicas ?? 0
              const ready = item.status?.readyReplicas ?? 0
              return (
                <Badge tone={desired > 0 && ready === desired ? 'ok' : desired === 0 ? 'neutral' : 'warn'}>
                  {ready}/{desired}
                </Badge>
              )
            },
          },
          { key: 'current', headerKey: 'resourceColumns.current', render: (item) => item.status?.replicas ?? 0 },
          { key: 'owner', headerKey: 'resourceColumns.owner', render: ownerCell },
          {
            key: 'images',
            headerKey: 'resourceColumns.images',
            render: (item) => listCell((item.spec?.template?.spec?.containers || []).map((c: any) => c.image), 2),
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

export function ReplicationControllersPage() {
  const { yamlButton, yamlModal } = useYamlModal('replicationcontrollers', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.replicationcontrollers"
        namespaced
        resourceKey="replicationcontrollers"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="replicationcontrollers" item={item} />,
          },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'ready',
            headerKey: 'resourceColumns.ready',
            render: (item) => {
              const desired = item.spec?.replicas ?? 0
              const ready = item.status?.readyReplicas ?? 0
              return (
                <Badge tone={desired > 0 && ready === desired ? 'ok' : desired === 0 ? 'neutral' : 'warn'}>
                  {ready}/{desired}
                </Badge>
              )
            },
          },
          { key: 'current', headerKey: 'resourceColumns.current', render: (item) => item.status?.replicas ?? 0 },
          { key: 'age', headerKey: 'common.age', render: ageCell },
          { key: 'created', headerKey: 'common.created', render: createdCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function PodTemplatesPage() {
  const { yamlButton, yamlModal } = useYamlModal('podtemplates', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.podtemplates"
        namespaced
        resourceKey="podtemplates"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="podtemplates" item={item} /> },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'containers',
            headerKey: 'resourceColumns.containers',
            render: (item) => listCell((item.template?.spec?.containers || []).map((c: any) => c.name)),
          },
          {
            key: 'images',
            headerKey: 'resourceColumns.images',
            render: (item) => listCell((item.template?.spec?.containers || []).map((c: any) => c.image), 2),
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

// --- Network ---

export function EndpointsPage() {
  const { yamlButton, yamlModal } = useYamlModal('endpoints', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.endpoints"
        namespaced
        resourceKey="endpoints"
        subtitleKey="resourcePages.endpoints.subtitle"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="endpoints" item={item} /> },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'addresses',
            headerKey: 'resourceColumns.addresses',
            render: (item) =>
              listCell(
                (item.subsets || []).flatMap((s: any) => (s.addresses || []).map((a: any) => a.ip)),
                3,
              ),
          },
          {
            key: 'ports',
            headerKey: 'resourceColumns.ports',
            render: (item) =>
              listCell(
                (item.subsets || []).flatMap((s: any) =>
                  (s.ports || []).map((p: any) => `${p.port}/${p.protocol || 'TCP'}`),
                ),
                4,
              ),
          },
          {
            key: 'notready',
            headerKey: 'resourceColumns.notReady',
            render: (item) => {
              const count = (item.subsets || []).reduce(
                (sum: number, s: any) => sum + (s.notReadyAddresses || []).length,
                0,
              )
              return count > 0 ? <Badge tone="warn">{count}</Badge> : <Badge tone="neutral">0</Badge>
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

export function EndpointSlicesPage() {
  const { yamlButton, yamlModal } = useYamlModal('endpointslices', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.endpointslices"
        namespaced
        resourceKey="endpointslices"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="endpointslices" item={item} /> },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'family',
            headerKey: 'resourceColumns.addressType',
            render: (item) => <Badge tone="neutral">{item.addressType || '-'}</Badge>,
          },
          {
            key: 'service',
            headerKey: 'resourceColumns.service',
            render: (item) => {
              const svc = item.metadata?.labels?.['kubernetes.io/service-name']
              if (!svc) return '-'
              const ns = metaNamespace(item)
              return (
                <Link className="font-mono text-xs text-cyan hover:underline" to={`/services/${ns}/${svc}`}>
                  {svc}
                </Link>
              )
            },
          },
          {
            key: 'endpoints',
            headerKey: 'resourceColumns.endpoints',
            render: (item) => {
              const eps = item.endpoints || []
              const ready = eps.filter((e: any) => e.conditions?.ready !== false).length
              return (
                <Badge tone={eps.length && ready === eps.length ? 'ok' : eps.length ? 'warn' : 'neutral'}>
                  {ready}/{eps.length}
                </Badge>
              )
            },
          },
          {
            key: 'addresses',
            headerKey: 'resourceColumns.addresses',
            render: (item) => listCell((item.endpoints || []).flatMap((e: any) => e.addresses || []), 3),
          },
          {
            key: 'ports',
            headerKey: 'resourceColumns.ports',
            render: (item) =>
              listCell((item.ports || []).map((p: any) => `${p.port}/${p.protocol || 'TCP'}`), 4),
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function IngressClassesPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('ingressclasses', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.ingressclasses"
        resourceKey="ingressclasses"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <ResourceName resource="ingressclasses" item={item} namespaced={false} />,
          },
          {
            key: 'controller',
            headerKey: 'resourceColumns.controller',
            render: (item) => <span className="font-mono text-xs">{item.spec?.controller || '-'}</span>,
          },
          {
            key: 'params',
            headerKey: 'resourceColumns.parameters',
            render: (item) => {
              const p = item.spec?.parameters
              if (!p) return '-'
              return <span className="font-mono text-xs">{`${p.kind}/${p.name}`}</span>
            },
          },
          {
            key: 'default',
            headerKey: 'resourceColumns.default',
            render: (item) =>
              item.metadata?.annotations?.['ingressclass.kubernetes.io/is-default-class'] === 'true' ? (
                <Badge tone="ok">{t('common.yes')}</Badge>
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

export function ServiceCIDRsPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('servicecidrs', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.servicecidrs"
        resourceKey="servicecidrs"
        subtitleKey="resourcePages.serviceCidrs.subtitle"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="servicecidrs" item={item} namespaced={false} /> },
          {
            key: 'cidrs',
            headerKey: 'resourceColumns.cidrs',
            render: (item) => listCell(item.spec?.cidrs || [], 4),
          },
          {
            key: 'ready',
            headerKey: 'resourceColumns.ready',
            render: (item) => {
              const cond = (item.status?.conditions || []).find((c: any) => c.type === 'Ready')
              if (!cond) return <Badge tone="neutral">{t('resourceList.unknown')}</Badge>
              return <Badge tone={cond.status === 'True' ? 'ok' : 'warn'}>{cond.status}</Badge>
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

// --- Cluster / scheduling ---

export function PriorityClassesPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('priorityclasses', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.priorityclasses"
        resourceKey="priorityclasses"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="priorityclasses" item={item} namespaced={false} /> },
          {
            key: 'value',
            headerKey: 'resourceColumns.value',
            render: (item) => <span className="font-mono text-xs">{item.value ?? '-'}</span>,
          },
          {
            key: 'global',
            headerKey: 'resourceColumns.globalDefault',
            render: (item) =>
              item.globalDefault ? (
                <Badge tone="accent">{t('common.yes')}</Badge>
              ) : (
                <Badge tone="neutral">{t('common.no')}</Badge>
              ),
          },
          {
            key: 'preemption',
            headerKey: 'resourceColumns.preemption',
            render: (item) => item.preemptionPolicy || 'PreemptLowerPriority',
          },
          {
            key: 'desc',
            headerKey: 'resourceColumns.description',
            render: (item) => (
              <span className="text-xs" title={item.description || ''}>
                {item.description || '-'}
              </span>
            ),
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function RuntimeClassesPage() {
  const { yamlButton, yamlModal } = useYamlModal('runtimeclasses', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.runtimeclasses"
        resourceKey="runtimeclasses"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="runtimeclasses" item={item} namespaced={false} /> },
          {
            key: 'handler',
            headerKey: 'resourceColumns.handler',
            render: (item) => <span className="font-mono text-xs">{item.handler || '-'}</span>,
          },
          {
            key: 'nodeSelector',
            headerKey: 'resourceColumns.nodeSelector',
            render: (item) =>
              listCell(
                Object.entries(item.scheduling?.nodeSelector || {}).map(([k, v]) => `${k}=${v}`),
                2,
              ),
          },
          {
            key: 'tolerations',
            headerKey: 'resourceColumns.tolerations',
            render: (item) => (item.scheduling?.tolerations || []).length || 0,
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

export function LeasesPage() {
  const { yamlButton, yamlModal } = useYamlModal('leases', true)
  return (
    <>
      <ResourceListPage
        titleKey="nav.leases"
        namespaced
        resourceKey="leases"
        subtitleKey="resourcePages.leases.subtitle"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="leases" item={item} /> },
          { key: 'ns', headerKey: 'common.namespace', render: (item) => metaNamespace(item) },
          {
            key: 'holder',
            headerKey: 'resourceColumns.holder',
            render: (item) => (
              <span className="font-mono text-xs" title={item.spec?.holderIdentity || ''}>
                {item.spec?.holderIdentity || '-'}
              </span>
            ),
          },
          {
            key: 'duration',
            headerKey: 'resourceColumns.leaseDuration',
            render: (item) =>
              item.spec?.leaseDurationSeconds != null ? `${item.spec.leaseDurationSeconds}s` : '-',
          },
          {
            key: 'renew',
            headerKey: 'resourceColumns.renewed',
            render: (item) => <AgeCell value={item.spec?.renewTime} />,
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

// --- Admission control ---

function webhookColumns(resource: string) {
  return [
    { key: 'name', headerKey: 'common.name', render: (item: any) => <ResourceName resource={resource} item={item} namespaced={false} /> },
    {
      key: 'webhooks',
      headerKey: 'resourceColumns.webhooks',
      render: (item: any) => (item.webhooks || []).length,
    },
    {
      key: 'targets',
      headerKey: 'resourceColumns.services',
      render: (item: any) =>
        listCell(
          (item.webhooks || []).map((w: any) =>
            w.clientConfig?.service
              ? `${w.clientConfig.service.namespace}/${w.clientConfig.service.name}`
              : w.clientConfig?.url || '',
          ),
          2,
        ),
    },
    {
      key: 'failurePolicy',
      headerKey: 'resourceColumns.failurePolicy',
      render: (item: any) => {
        const policies = Array.from(
          new Set((item.webhooks || []).map((w: any) => w.failurePolicy || 'Fail')),
        )
        if (!policies.length) return '-'
        return (
          <Badge tone={policies.includes('Fail') ? 'warn' : 'neutral'}>{policies.join(', ')}</Badge>
        )
      },
    },
    {
      key: 'resources',
      headerKey: 'resourceColumns.rules',
      render: (item: any) =>
        listCell(
          (item.webhooks || []).flatMap((w: any) =>
            (w.rules || []).flatMap((r: any) => r.resources || []),
          ),
          3,
        ),
    },
    { key: 'age', headerKey: 'common.age', render: ageCell },
  ]
}

export function MutatingWebhooksPage() {
  const { yamlButton, yamlModal } = useYamlModal('mutatingwebhookconfigurations', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.mutatingwebhooks"
        resourceKey="mutatingwebhookconfigurations"
        columns={webhookColumns('mutatingwebhookconfigurations')}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function ValidatingWebhooksPage() {
  const { yamlButton, yamlModal } = useYamlModal('validatingwebhookconfigurations', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.validatingwebhooks"
        resourceKey="validatingwebhookconfigurations"
        columns={webhookColumns('validatingwebhookconfigurations')}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

// --- Storage ---

export function VolumeAttachmentsPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('volumeattachments', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.volumeattachments"
        resourceKey="volumeattachments"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="volumeattachments" item={item} namespaced={false} /> },
          {
            key: 'attacher',
            headerKey: 'resourceColumns.attacher',
            render: (item) => <span className="font-mono text-xs">{item.spec?.attacher || '-'}</span>,
          },
          {
            key: 'pv',
            headerKey: 'resourceColumns.persistentVolume',
            render: (item) => {
              const pv = item.spec?.source?.persistentVolumeName
              if (!pv) return '-'
              return (
                <Link className="font-mono text-xs text-cyan hover:underline" to={`/persistentvolumes/${pv}`}>
                  {pv}
                </Link>
              )
            },
          },
          {
            key: 'node',
            headerKey: 'resourceColumns.node',
            render: (item) => {
              const node = item.spec?.nodeName
              if (!node) return '-'
              return (
                <Link className="font-mono text-xs text-cyan hover:underline" to={`/nodes/${node}`}>
                  {node}
                </Link>
              )
            },
          },
          {
            key: 'attached',
            headerKey: 'resourceColumns.attached',
            render: (item) =>
              item.status?.attached ? (
                <Badge tone="ok">{t('common.yes')}</Badge>
              ) : (
                <Badge tone="warn">{t('common.no')}</Badge>
              ),
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function CSIDriversPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('csidrivers', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.csidrivers"
        resourceKey="csidrivers"
        columns={[
          { key: 'name', headerKey: 'common.name', render: (item) => <ResourceName resource="csidrivers" item={item} namespaced={false} /> },
          {
            key: 'attach',
            headerKey: 'resourceColumns.attachRequired',
            render: (item) =>
              item.spec?.attachRequired ? (
                <Badge tone="accent">{t('common.yes')}</Badge>
              ) : (
                <Badge tone="neutral">{t('common.no')}</Badge>
              ),
          },
          {
            key: 'podinfo',
            headerKey: 'resourceColumns.podInfoOnMount',
            render: (item) => (item.spec?.podInfoOnMount ? t('common.yes') : t('common.no')),
          },
          {
            key: 'modes',
            headerKey: 'resourceColumns.volumeModes',
            render: (item) => listCell(item.spec?.volumeLifecycleModes || [], 2),
          },
          {
            key: 'fsgroup',
            headerKey: 'resourceColumns.fSGroupPolicy',
            render: (item) => item.spec?.fsGroupPolicy || '-',
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

export function CSINodesPage() {
  const { t } = useTranslation()
  const { yamlButton, yamlModal } = useYamlModal('csinodes', false)
  return (
    <>
      <ResourceListPage
        titleKey="nav.csinodes"
        resourceKey="csinodes"
        columns={[
          {
            key: 'name',
            headerKey: 'common.name',
            render: (item) => <>
              {<ResourceName resource="csinodes" item={item} namespaced={false} />}
              <Link className="ml-2 shrink-0 text-xs text-text-dim hover:text-cyan"
                to={'/nodes/' + encodeURIComponent(item.metadata.name)}>{t('resourceColumns.node')}</Link>
            </>,
          },
          {
            key: 'drivers',
            headerKey: 'resourceColumns.drivers',
            render: (item) => listCell((item.spec?.drivers || []).map((d: any) => d.name), 2),
          },
          {
            key: 'nodeIds',
            headerKey: 'resourceColumns.nodeIDs',
            render: (item) => listCell((item.spec?.drivers || []).map((d: any) => d.nodeID), 2),
          },
          {
            key: 'maxVolumes',
            headerKey: 'resourceColumns.maxVolumes',
            render: (item) =>
              listCell(
                (item.spec?.drivers || [])
                  .map((d: any) => (d.allocatable?.count != null ? String(d.allocatable.count) : ''))
                  .filter(Boolean),
                2,
              ),
          },
          { key: 'age', headerKey: 'common.age', render: ageCell },
        ]}
        actions={(item) => yamlButton(item)}
      />
      {yamlModal}
    </>
  )
}

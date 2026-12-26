import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui'
import { ageAndCreatedColumns } from '@/components/resourceTimeColumns'
import { ResourceListPage } from '@/components/ResourceListPage'
import { ResourceName } from '@/components/ResourceName'
import { NodeOpsControls } from '@/components/NodeOpsControls'
import { formatNodeTaints, nodeIsCordoned, nodeIsReady } from '@/lib/nodeStatus'
import { useAuth } from '@/store/auth'

export function NodesPage() {
  const { t } = useTranslation()
  const { canMutate, isAdmin } = useAuth()
  return (
    <ResourceListPage
      titleKey="nodes.title"
      subtitleKey="nodes.subtitle"
      resourceKey="nodes"
      creatable={false}
      columns={[
        {
          key: 'name', headerKey: 'common.name', render: node => {
            const name = node.metadata?.name
            return <>
              {<ResourceName resource="nodes" item={node} namespaced={false} />}
              {isAdmin && (
                <Link className="ml-2 text-xs text-text-dim hover:text-cyan" to={`/shell?node=${encodeURIComponent(name)}`}>
                  {t('shell.connectNode')}
                </Link>
              )}
            </>
          },
        },
        {
          key: 'status', headerKey: 'common.status', render: node => (
            <div className="flex flex-wrap items-center gap-1">
              <Badge tone={nodeIsReady(node) ? 'ok' : 'danger'}>{t(nodeIsReady(node) ? 'resourceColumns.ready' : 'resourceColumns.notReady')}</Badge>
              {nodeIsCordoned(node) && <Badge tone="warn">{t('nodeOps.schedulingDisabled')}</Badge>}
            </div>
          ),
        },
        {
          key: 'roles', headerKey: 'resourceColumns.roles', render: node => Object.keys(node.metadata?.labels || {})
            .filter(k => k.startsWith('node-role.kubernetes.io/'))
            .map(k => k.replace('node-role.kubernetes.io/', '')).join(', ') || 'worker',
        },
        {
          key: 'taints', headerKey: 'resourceColumns.taints', render: node => {
            const taints = formatNodeTaints(node)
            return taints.length ? <span className="font-mono text-xs" title={taints.join('\n')}>{taints.length}</span> : '-'
          },
        },
        { key: 'version', headerKey: 'resourceColumns.version', render: node => <span className="font-mono text-xs">{node.status?.nodeInfo?.kubeletVersion || '-'}</span> },
        ...ageAndCreatedColumns,
      ]}
      actions={canMutate('nodes') ? node => <NodeOpsControls node={node} compact /> : undefined}
    />
  )
}

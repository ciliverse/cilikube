const resources: Record<string, string> = {
  Pod: 'pods', Deployment: 'deployments', StatefulSet: 'statefulsets', DaemonSet: 'daemonsets',
  Job: 'jobs', CronJob: 'cronjobs', Service: 'services', Ingress: 'ingresses', HTTPRoute: 'httproutes',
  EndpointSlice: 'endpointslices', NetworkPolicy: 'networkpolicies', ConfigMap: 'configmaps',
  PodDisruptionBudget: 'poddisruptionbudgets', PersistentVolumeClaim: 'persistentvolumeclaims',
  ReplicaSet: 'replicasets', ReplicationController: 'replicationcontrollers',
}

export function insightLink(kind: string, namespace: string | undefined, name: string) {
  if (!/^[a-z0-9][a-z0-9.-]*$/.test(name)) return ''
  if (kind === 'Node') return '/nodes/' + name
  if (!Object.hasOwn(resources, kind) || !namespace || !/^[a-z0-9][a-z0-9-]*$/.test(namespace)) return ''
  return '/' + resources[kind] + '/' + namespace + '/' + name
}

export const scopedDetailResources = new Set([
  ...Object.values(resources), 'secrets', 'horizontalpodautoscalers', 'gateways', 'serviceaccounts',
  'resourcequotas', 'limitranges', 'roles', 'rolebindings', 'podtemplates', 'endpoints', 'leases',
])
export const clusterDetailResources = new Set([
  'gatewayclasses', 'persistentvolumes', 'storageclasses', 'clusterroles', 'clusterrolebindings',
  'nodes', 'namespaces', 'ingressclasses', 'servicecidrs', 'priorityclasses', 'runtimeclasses',
  'mutatingwebhookconfigurations', 'validatingwebhookconfigurations', 'volumeattachments', 'csidrivers', 'csinodes',
])

export function amount(value: number | null | undefined, cpu: boolean) {
  if (value == null || !Number.isFinite(value)) return '—'
  if (value === 0) return cpu ? '0 m' : '0 MiB'
  const scaled = cpu ? value : value / 1048576
  return (scaled < 0.1 ? '<0.1' : String(Math.round(scaled * 10) / 10)) + (cpu ? ' m' : ' MiB')
}

export function argoOwner(obj: any): string {
  const tracking = obj?.metadata?.annotations?.['argocd.argoproj.io/tracking-id']
  const label = obj?.metadata?.labels?.['argocd.argoproj.io/instance']
  return (typeof tracking === 'string' && tracking.split(':')[0]) || (typeof label === 'string' && label) || ''
}

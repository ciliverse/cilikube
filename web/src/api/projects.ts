import { apiDelete, apiGet, apiPost, apiPut } from '@/lib/api'
import type { AllocationPreview, Budget, Project, ProjectDetail, RequestAllocation, Team } from '@/lib/projects'

const admin = '/api/v1/admin/projects'
const teams = '/api/v1/admin/teams'
const own = '/api/v1/me/projects'

export const listProjects = () => apiGet<Project[]>(own)
export const projectDetail = (id: string, signal: AbortSignal) => apiGet<ProjectDetail>(own + '/' + id, undefined, signal)
export const listTeams = () => apiGet<Team[]>(teams)
export const createTeam = (name: string) => apiPost<Team>(teams, { name })
export const deleteTeam = (id: string) => apiDelete(teams + '/' + id)
export const setMember = (id: string, username: string, role: string) =>
  apiPut(teams + '/' + id + '/members', { username, role })
export const removeMember = (id: string, user: number) => apiDelete(teams + '/' + id + '/members/' + user)
export const saveProject = (name: string, teamId: string, budget: Budget, p?: Project) =>
  p ? apiPut<Project>(admin + '/' + p.id, { name, teamId, budget, revision: p.revision })
    : apiPost<Project>(admin, { name, teamId, budget })
export const deleteProject = (p: Project) => apiDelete(admin + '/' + p.id, { revision: p.revision })
export const previewAllocation = (id: string, input: RequestAllocation) =>
  apiPost<AllocationPreview>(admin + '/' + id + '/namespaces/_preview', input)
export const confirmAllocation = (id: string, clusterId: string, ticket: string) =>
  apiPost(admin + '/' + id + '/namespaces', { clusterId, ticket }, 30_000)
export const reconcileAllocation = (id: string, allocation: string, namespace: string, release: boolean, retry: boolean) =>
  apiPost(admin + '/' + id + '/namespaces/' + allocation + '/reconcile', { namespace, release, retry })

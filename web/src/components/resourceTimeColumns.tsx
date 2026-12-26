import type { ResourceColumn } from './ResourceListPage'
import { AgeCell, CreatedCell } from '@/components/AgeCell'
import { metaCreated } from '@/api/resources'

/** Age column — relative (k9s style). */
export function ageCell(item: any) {
  return <AgeCell value={metaCreated(item)} />
}

/** Created column — absolute local time. */
export function createdCell(item: any) {
  return <CreatedCell value={metaCreated(item)} />
}

/** Pair of columns: Age then Created — drop into ResourceListPage columns arrays. */
export const ageAndCreatedColumns: ResourceColumn[] = [
  { key: 'age', headerKey: 'common.age', render: ageCell },
  { key: 'created', headerKey: 'common.created', render: createdCell },
]

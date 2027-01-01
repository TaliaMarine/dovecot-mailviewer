import { api as defaultApi, type createApi } from '@/api/client'
import { problemOf } from '@/api/problems'
import type { components } from '@/api/schema'
import type { Chain, ChainAction } from './chain'

type Api = ReturnType<typeof createApi>
export type Batch = components['schemas']['BulkBatch']

export interface StagedStep {
  action: ChainAction
  batch: Batch
}

export class ChainError extends Error {}

const body = (query: string, a: ChainAction) => ({
  selection: { query },
  action: a.kind.startsWith('tag') ? { kind: a.kind, tag: a.name } : { kind: a.kind, case: a.name },
})

/** Stages every action of a chain on the chain's search. Nothing changes until applyAll. */
export async function stageAll(chain: Chain, client: Api = defaultApi): Promise<StagedStep[]> {
  const out: StagedStep[] = []
  for (const action of chain.actions) {
    const res = await client.POST('/bulk', { body: body(chain.query, action) as never })
    if (!res.data) throw new ChainError(problemOf(res.error, res.response).detail || 'That did not work.')
    out.push({ action, batch: res.data })
  }
  return out
}

/**
 * Applies staged steps in order. If one fails, the ones before it are undone, so that a chain is all done or none of it.
 */
export async function applyAll(steps: StagedStep[], client: Api = defaultApi): Promise<StagedStep[]> {
  const done: StagedStep[] = []
  for (const s of steps) {
    const res = await client.POST('/bulk/{id}/apply', { params: { path: { id: s.batch.id } } })
    if (!res.data) {
      await undoAll(done, client)
      throw new ChainError(problemOf(res.error, res.response).detail || 'That did not work. Nothing was changed.')
    }
    done.push({ action: s.action, batch: res.data })
  }
  return done
}

/** Undoes applied steps, last first. */
export async function undoAll(steps: StagedStep[], client: Api = defaultApi): Promise<StagedStep[]> {
  const out: StagedStep[] = []
  for (const s of [...steps].reverse()) {
    const res = await client.POST('/bulk/{id}/undo', { params: { path: { id: s.batch.id } } })
    if (!res.data) throw new ChainError(problemOf(res.error, res.response).detail || 'Undo did not work.')
    out.unshift({ action: s.action, batch: res.data })
  }
  return out
}

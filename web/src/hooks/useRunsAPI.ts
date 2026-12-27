// useRunsAPI.ts — read-only client for the console run surface (Sprint 21e).
// Endpoints delivered by 21a. Kept separate from useAPI so the observability
// surface can evolve without touching the pipeline/draft client.
import { useCallback } from 'react'
import { fetchJSON } from './useAPI'

export type RunStatus = 'running' | 'completed' | 'failed' | 'paused' | 'unknown'

export interface RunSummary {
  id: string
  pipeline: string
  status: RunStatus
  started_at: number          // Unix SECONDS (memory.Event), not RFC3339
  finished_at?: number
  duration_seconds: number
  stages: number
  cost_usd: number
  error?: string
}

export interface RunEvent {
  id: string
  stage_id?: string
  type: string
  timestamp: number
  data?: Record<string, unknown>
}

export interface RunDetail extends RunSummary {
  events: RunEvent[]
}

export interface LogEntry {
  [key: string]: unknown
}

export interface LogsResponse {
  file: string
  lines: LogEntry[]
  returned: number
  matched_total: number
  scanned_lines: number
  window_bytes: number
  truncated: boolean
  body_included: boolean
  filters: { pipeline?: string; level?: string; event?: string; provider?: string }
}

export interface LogsQuery {
  lines?: number
  pipeline?: string
  level?: string
  event?: string
  provider?: string
  includeBody?: boolean
}

export function useRunsAPI() {
  const listRuns = useCallback(async (pipeline: string, limit = 200): Promise<RunSummary[]> => {
    const body = await fetchJSON<{ runs?: RunSummary[] }>(
      `/api/v1/pipelines/${encodeURIComponent(pipeline)}/runs?limit=${limit}`
    )
    return Array.isArray(body.runs) ? body.runs : []
  }, [])

  const getRun = useCallback(async (pipeline: string, runID: string): Promise<RunDetail> => {
    return fetchJSON<RunDetail>(
      `/api/v1/pipelines/${encodeURIComponent(pipeline)}/runs/${encodeURIComponent(runID)}`
    )
  }, [])

  const getLogs = useCallback(async (q: LogsQuery): Promise<LogsResponse> => {
    const params = new URLSearchParams()
    params.set('lines', String(q.lines ?? 200))
    if (q.pipeline) params.set('pipeline', q.pipeline)
    if (q.level) params.set('level', q.level)
    if (q.event) params.set('event', q.event)
    if (q.provider) params.set('provider', q.provider)
    if (q.includeBody) params.set('include_body', 'true')
    return fetchJSON<LogsResponse>(`/api/v1/logs?${params.toString()}`)
  }, [])

  return { listRuns, getRun, getLogs }
}
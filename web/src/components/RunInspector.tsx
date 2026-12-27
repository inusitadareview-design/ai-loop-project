import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { PipelineSummary } from '../hooks/useAPI'
import {
  useRunsAPI,
  type LogEntry,
  type LogsResponse,
  type RunDetail,
  type RunSummary,
} from '../hooks/useRunsAPI'

interface RunInspectorProps {
  pipelines: PipelineSummary[]
  /** Changes whenever a WebSocket event arrives; refreshes run state. */
  liveEventCount: number
  /** Count of live http_* tracer events for this pipeline. Each increment
      triggers a log refresh — the server stays the source of ordering and
      dedup, so the client never merges two streams. Optional: absent = 0. */
  httpEventCount?: number
}

/** Coerce API numbers at the boundary — undefined <= 0 is false, NaN ?? 0 stays NaN. */
function finite(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

/** Run timestamps are Unix seconds, so multiply before constructing a Date. */
function clock(seconds: number): string {
  const ms = finite(seconds) * 1000
  if (ms <= 0) return '--:--:--'
  return new Date(ms).toLocaleTimeString(undefined, {
    hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
  })
}

function duration(seconds: number): string {
  const s = Math.max(0, Math.round(finite(seconds)))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  const rest = s % 60
  return rest === 0 ? `${m}m` : `${m}m ${rest}s`
}

function cost(value: number): string {
  // Free-tier micro-costs are real; toFixed(2) would hide them.
  return `$${finite(value).toFixed(4)}`
}

const STATUS_LABEL: Record<string, string> = {
  running: 'Running',
  completed: 'Completed',
  failed: 'Failed',
  paused: 'Paused',
  unknown: 'Unknown',
}

function logSummary(entry: LogEntry): string {
  const event = text(entry.event)
  if (event === 'http_request' || event === 'http_response' || event === 'http_error') {
    const method = text(entry.method)
    const status = finite(entry.response_status)
    const latency = finite(entry.response_latency_ms)
    const tokens = finite(entry.request_tokens_est)
    const parts = [method || 'HTTP']
    if (status > 0) parts.push(String(status))
    if (latency > 0) parts.push(`${latency}ms`)
    if (tokens > 0) parts.push(`${tokens} tok`)
    return parts.join('  ')
  }
  return text(entry.message) || event || 'log entry'
}

export default function RunInspector({
  pipelines,
  liveEventCount,
  httpEventCount = 0,
}: RunInspectorProps) {  const { listRuns, getRun, getLogs } = useRunsAPI()

  const [pipeline, setPipeline] = useState('')
  const [runs, setRuns] = useState<RunSummary[]>([])
  const [selected, setSelected] = useState('')
  const [detail, setDetail] = useState<RunDetail | null>(null)
  const [logs, setLogs] = useState<LogsResponse | null>(null)
  const [live, setLive] = useState(true)
  const [includeBody, setIncludeBody] = useState(false)
  const [onlyErrors, setOnlyErrors] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [loadingRuns, setLoadingRuns] = useState(false)

  const termRef = useRef<HTMLDivElement>(null)

  // Pick a pipeline as soon as one is available.
  useEffect(() => {
    if (!pipeline && pipelines.length > 0) setPipeline(pipelines[0].name)
  }, [pipelines, pipeline])

  const refreshRuns = useCallback(() => {
    if (!pipeline) return
    setLoadingRuns(true)
    listRuns(pipeline)
      .then((data) => { setRuns(data); setError(null) })
      .catch((err) => setError(err instanceof Error ? err.message : 'Failed to load runs'))
      .finally(() => setLoadingRuns(false))
  }, [pipeline, listRuns])

  useEffect(() => { refreshRuns() }, [refreshRuns, liveEventCount])

  useEffect(() => {
    if (!pipeline || !selected) { setDetail(null); return }
    getRun(pipeline, selected)
      .then(setDetail)
      .catch((err) => setError(err instanceof Error ? err.message : 'Failed to load run'))
  }, [pipeline, selected, getRun, liveEventCount])

  const refreshLogs = useCallback(() => {
    if (!pipeline) return
    getLogs({
      lines: 200,
      pipeline,
      level: onlyErrors ? 'error' : undefined,
      includeBody,
    })
      .then(setLogs)
      .catch(() => { /* log tail is best-effort; run state owns the error banner */ })
  }, [pipeline, onlyErrors, includeBody, getLogs])

  useEffect(() => { refreshLogs() }, [refreshLogs])

  // Event-driven, not timed: the tracer broadcasts http_* over the hub
  // (21b p3), so each new provider call refreshes the tail. Nothing polls
  // while idle. The Live toggle gates whether push triggers a refresh.
  useEffect(() => {
    if (!live) return
    refreshLogs()
  }, [httpEventCount, live, refreshLogs])

  useEffect(() => {
    const node = termRef.current
    if (node && live) node.scrollTop = node.scrollHeight
  }, [logs, live])

  const stages = useMemo(() => {
    if (!detail) return []
    const seen = new Map<string, { id: string; last: number; count: number }>()
    for (const ev of detail.events) {
      if (!ev.stage_id) continue
      const prev = seen.get(ev.stage_id)
      seen.set(ev.stage_id, {
        id: ev.stage_id,
        last: finite(ev.timestamp),
        count: (prev?.count ?? 0) + 1,
      })
    }
    return Array.from(seen.values())
  }, [detail])

  if (pipelines.length === 0) {
    return (
      <div className="empty-state">
        <h2 className="empty-state-title">No pipelines to inspect</h2>
        <p>Create a pipeline and run it once to see its executions here.</p>
      </div>
    )
  }

  return (
    <div className="inspector">
      <aside className="inspector-runs" aria-label="Run history">
        <div className="inspector-runs-head">
          <label className="inspector-field">
            <span className="inspector-field-label">Pipeline</span>
            <select
              value={pipeline}
              onChange={(e) => { setPipeline(e.target.value); setSelected('') }}
            >
              {pipelines.map((p) => (
                <option key={p.name} value={p.name}>{p.name}</option>
              ))}
            </select>
          </label>
          <button
            type="button"
            className="btn btn--ghost btn--small"
            onClick={refreshRuns}
            disabled={loadingRuns}
          >
            {loadingRuns ? 'Refreshing…' : 'Refresh'}
          </button>
        </div>

        {error && <div className="inspector-error" role="alert">{error}</div>}

        {runs.length === 0 && !loadingRuns && (
          <p className="inspector-empty">
            No runs recorded for this pipeline yet. Trigger one from the Pipelines page.
          </p>
        )}

        <ul className="inspector-run-list">
          {runs.map((run) => (
            <li key={run.id}>
              <button
                type="button"
                className={`inspector-run ${selected === run.id ? 'inspector-run--active' : ''}`}
                aria-current={selected === run.id ? 'true' : undefined}
                onClick={() => setSelected(run.id)}
              >
                <span className={`inspector-dot inspector-dot--${run.status}`} aria-hidden="true" />
                <span className="inspector-run-main">
                  <span className="inspector-run-time">{clock(run.started_at)}</span>
                  <span className="inspector-run-meta">
                    {STATUS_LABEL[run.status] ?? run.status} · {duration(run.duration_seconds)} · {finite(run.stages)} stages
                  </span>
                </span>
                <span className="inspector-run-cost">{cost(run.cost_usd)}</span>
              </button>
            </li>
          ))}
        </ul>
      </aside>

      <section className="inspector-detail" aria-label="Run detail">
        {!detail && (
          <div className="inspector-placeholder">
            Select a run to inspect its stages, outputs and provider calls.
          </div>
        )}

        {detail && (
          <>
            <header className="inspector-detail-head">
              <div>
                <h3 className="inspector-title">{detail.pipeline}</h3>
                <p className="inspector-subtitle">
                  {clock(detail.started_at)} · {duration(detail.duration_seconds)} · {cost(detail.cost_usd)}
                </p>
              </div>
              <span className={`inspector-status inspector-status--${detail.status}`}>
                {STATUS_LABEL[detail.status] ?? detail.status}
              </span>
            </header>

            {detail.error && (
              <div className="inspector-error" role="alert">{detail.error}</div>
            )}

            {stages.length > 0 && (
              <ol className="inspector-stages">
                {stages.map((s) => (
                  <li key={s.id} className="inspector-stage">
                    <span className="inspector-stage-name">{s.id}</span>
                    <span className="inspector-stage-time">{clock(s.last)}</span>
                  </li>
                ))}
              </ol>
            )}

            <div className="inspector-terminal-head">
              <span className="inspector-terminal-title">Provider calls</span>
              <span className="inspector-terminal-mode">
                {live ? 'push' : 'paused'}
              </span>
              <div className="inspector-toggles">
                <button
                  type="button"
                  className={`inspector-toggle ${live ? 'inspector-toggle--on' : ''}`}
                  aria-pressed={live}
                  onClick={() => setLive((v) => !v)}
                >
                  Live
                </button>
                <button
                  type="button"
                  className={`inspector-toggle ${onlyErrors ? 'inspector-toggle--on' : ''}`}
                  aria-pressed={onlyErrors}
                  onClick={() => setOnlyErrors((v) => !v)}
                >
                  Errors only
                </button>
                <button
                  type="button"
                  className={`inspector-toggle ${includeBody ? 'inspector-toggle--on' : ''}`}
                  aria-pressed={includeBody}
                  onClick={() => setIncludeBody((v) => !v)}
                  title="Response bodies may contain generated article text"
                >
                  Bodies
                </button>
              </div>
            </div>

            <div className="inspector-terminal" ref={termRef} role="log" aria-live="polite">
              {(!logs || logs.lines.length === 0) && (
                <p className="inspector-terminal-empty">
                  No log lines matched this pipeline in the current window.
                </p>
              )}
              {logs?.lines.map((entry, index) => {
                const level = text(entry.level) || 'info'
                const provider = text(entry.provider)
                const body = text(entry.response_body)
                return (
                  <div key={`${text(entry.time) || index}-${index}`} className={`inspector-line inspector-line--${level}`}>
                    <span className="inspector-line-time">{text(entry.time).slice(11, 19) || '—'}</span>
                    <span className="inspector-line-provider">{provider || text(entry.event) || level}</span>
                    <span className="inspector-line-msg">{logSummary(entry)}</span>
                    {includeBody && body && (
                      <pre className="inspector-line-body">{body}</pre>
                    )}
                  </div>
                )
              })}
            </div>

            {logs && (
              <p className="inspector-terminal-foot">
                {logs.returned} of {logs.matched_total} matches
                · {logs.scanned_lines} lines scanned
                {logs.truncated ? ' · window truncated to the last 1 MiB' : ''}
                {logs.body_included ? ' · bodies included' : ' · bodies omitted'}
              </p>
            )}
          </>
        )}
      </section>
    </div>
  )
}
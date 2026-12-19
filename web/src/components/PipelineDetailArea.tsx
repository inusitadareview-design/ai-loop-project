import { useState, useEffect, useCallback } from 'react'
import { useAPI } from '../hooks/useAPI'
import { useRunsAPI } from '../hooks/useRunsAPI'
import type { Pipeline } from '../types/pipeline'
import type { RunSummary } from '../hooks/useRunsAPI'
import PipelineCard from './PipelineCard'
import type { PipelineSummary } from './PipelineCard'
import './PipelineDetailArea.css'

interface PipelineDetailAreaProps {
  pipelines: PipelineSummary[]
  onUpdate: () => void
  onViewMemory: (name: string) => void
  onEdit: (name: string) => void
}

type ViewState = { mode: 'grid' } | { mode: 'detail'; name: string }

function formatDuration(seconds: number): string {
  if (seconds < 60) return `${seconds}s`
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return `${m}m ${s}s`
}

function formatUSD(usd: number): string {
  return `$${usd.toFixed(4)}`
}

function statusClass(status: string): string {
  switch (status) {
    case 'completed': return 'status--success'
    case 'failed': return 'status--error'
    case 'running': return 'status--running'
    case 'paused': return 'status--warning'
    default: return 'status--unknown'
  }
}

export default function PipelineDetailArea({
  pipelines,
  onUpdate,
  onViewMemory,
  onEdit,
}: PipelineDetailAreaProps) {
  const [view, setView] = useState<ViewState>({ mode: 'grid' })
  const [detail, setDetail] = useState<Pipeline | null>(null)
  const [runs, setRuns] = useState<RunSummary[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const { getPipeline } = useAPI()
  const { listRuns } = useRunsAPI()

  const loadDetail = useCallback(async (name: string) => {
    setLoading(true)
    setError(null)
    try {
      const [pipeline, runList] = await Promise.all([
        getPipeline(name),
        listRuns(name, 20),
      ])
      setDetail(pipeline)
      setRuns(runList)
      setView({ mode: 'detail', name })
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load pipeline')
    } finally {
      setLoading(false)
    }
  }, [getPipeline, listRuns])

  // Load detail when navigating to a specific pipeline
  useEffect(() => {
    if (view.mode === 'detail' && !detail) {
      loadDetail(view.name)
    }
  }, [view, detail, loadDetail])

  const handleBack = () => {
    setView({ mode: 'grid' })
    setDetail(null)
    setRuns([])
    setError(null)
  }

  // Grid view
  if (view.mode === 'grid') {
    if (pipelines.length === 0) {
      return (
        <div className="empty-state">
          <p className="empty-state-title">No pipelines configured</p>
          <p>Create a pipeline to get started.</p>
        </div>
      )
    }
    return (
      <div className="pipeline-grid">
        {pipelines.map((p) => (
          <div key={p.name} data-testid={`pipeline-card-${p.name}`} onClick={() => loadDetail(p.name)} style={{ cursor: 'pointer' }}>
            <PipelineCard
              pipeline={p}
              onUpdate={(e?: React.MouseEvent) => { e?.stopPropagation(); onUpdate() }}
              onViewMemory={() => { /* handled by detail view header */ }}
              onEdit={() => { /* handled by detail view header */ }}
            />
          </div>
        ))}
      </div>
    )
  }

  // Detail view
  if (loading) {
    return <div className="loading-state" role="status">Loading pipeline details…</div>
  }

  if (error) {
    return (
      <div className="error-state">
        <p>{error}</p>
        <button type="button" className="btn btn--secondary" onClick={handleBack}>
          ← Back to pipelines
        </button>
      </div>
    )
  }

  if (!detail) {
    return null
  }

  return (
    <div className="pipeline-detail-area">
      {/* Header */}
      <div className="pipeline-detail-header">
        <button type="button" className="btn btn--ghost btn--small" onClick={handleBack}>
          ← Back
        </button>
        <div>
          <h2 className="pipeline-detail-name">{detail.name}</h2>
          {detail.description && (
            <p className="pipeline-detail-description">{detail.description}</p>
          )}
        </div>
        <div className="pipeline-detail-actions">
          <button type="button" className="btn btn--secondary btn--small" onClick={() => onEdit(detail.name)}>
            Edit
          </button>
          <button type="button" className="btn btn--secondary btn--small" onClick={() => onViewMemory(detail.name)}>
            Memory
          </button>
        </div>
      </div>

      {/* Stages table */}
      <section className="pipeline-detail-section">
        <h3>Stages ({detail.stages.length})</h3>
        <table className="data-table">
          <thead>
            <tr>
              <th>ID</th>
              <th>Action</th>
              <th>Depends on</th>
              <th>Output key</th>
              <th>Config</th>
            </tr>
          </thead>
          <tbody>
            {detail.stages.map((stage) => (
              <tr key={stage.id}>
                <td><code>{stage.id}</code></td>
                <td><span className="badge badge--action">{stage.action}</span></td>
                <td>{(stage.depends_on ?? []).join(', ') || '—'}</td>
                <td><code>{stage.output_key ?? '—'}</code></td>
                <td>
                  {stage.config && Object.keys(stage.config).length > 0
                    ? Object.keys(stage.config).join(', ')
                    : '—'}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      {/* Schedule card */}
      <section className="pipeline-detail-section">
        <h3>Schedule</h3>
        <div className="pipeline-detail-schedule">
          <div className="schedule-item">
            <strong>Enabled:</strong>{' '}
            <span className={detail.schedule.enabled ? 'text--success' : 'text--muted'}>
              {detail.schedule.enabled ? 'Yes' : 'No'}
            </span>
          </div>
          {detail.schedule.cron && (
            <div className="schedule-item">
              <strong>Cron:</strong> <code>{detail.schedule.cron}</code>
            </div>
          )}
        </div>
      </section>

      {/* Model info */}
      <section className="pipeline-detail-section">
        <h3>Model</h3>
        <div className="pipeline-detail-model">
          <div className="model-item">
            <strong>Preferred:</strong> <code>{detail.model.preferred}</code>
          </div>
          {detail.model.fallbacks && detail.model.fallbacks.length > 0 && (
            <div className="model-item">
              <strong>Fallbacks:</strong>{' '}
              {detail.model.fallbacks.map((f) => <code key={f}>{f}</code>).reduce((prev, curr) => <>
                {prev}, {curr}
              </>)}
            </div>
          )}
          <div className="model-item">
            <strong>Max tokens:</strong> {detail.model.max_tokens}
          </div>
        </div>
      </section>

      {/* Run history */}
      <section className="pipeline-detail-section">
        <h3>Recent Runs ({runs.length})</h3>
        {runs.length === 0 ? (
          <p className="text--muted">No runs recorded yet.</p>
        ) : (
          <table className="data-table">
            <thead>
              <tr>
                <th>Status</th>
                <th>Started</th>
                <th>Duration</th>
                <th>Stages</th>
                <th>Cost</th>
                <th>Error</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((run) => (
                <tr key={run.id}>
                  <td>
                    <span className={`status-badge ${statusClass(run.status)}`}>
                      {run.status}
                    </span>
                  </td>
                  <td>{new Date(run.started_at * 1000).toLocaleString()}</td>
                  <td>{formatDuration(run.duration_seconds)}</td>
                  <td>{run.stages}</td>
                  <td>{formatUSD(run.cost_usd)}</td>
                  <td className="text--error">{run.error ?? '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </div>
  )
}

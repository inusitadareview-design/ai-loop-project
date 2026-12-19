import { useCallback, useEffect, useState } from 'react'
import BudgetCard from './BudgetCard'
import './BudgetHistoryArea.css'

interface CostBreakdownEntry {
  key: string
  cost_usd: number
  count: number
}

interface CostBreakdown {
  by_pipeline: CostBreakdownEntry[]
  by_stage: CostBreakdownEntry[]
  by_provider: CostBreakdownEntry[]
  total_usd: number
  event_count: number
}

type LoadStatus = 'idle' | 'loading' | 'ok' | 'error'

function formatUSD(n: number): string {
  return `$${n.toFixed(4)}`
}

export default function BudgetHistoryArea() {
  const [status, setStatus] = useState<LoadStatus>('idle')
  const [breakdown, setBreakdown] = useState<CostBreakdown | null>(null)
  const [error, setError] = useState<string | null>(null)

  const fetchBreakdown = useCallback(async () => {
    setStatus('loading')
    setError(null)
    try {
      const res = await fetch('/api/v1/budget/breakdown')
      if (!res.ok) throw new Error(`HTTP ${res.status}`)
      const data: CostBreakdown = await res.json()
      setBreakdown(data)
      setStatus('ok')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load breakdown')
      setStatus('error')
    }
  }, [])

  useEffect(() => {
    fetchBreakdown()
    const interval = setInterval(fetchBreakdown, 30_000)
    return () => clearInterval(interval)
  }, [fetchBreakdown])

  return (
    <div className="budget-history-area">
      {/* Existing gauge card */}
      <BudgetCard />

      {/* Breakdown sections */}
      <section className="budget-history-breakdown" aria-label="Cost breakdown">
        <header className="budget-history-header">
          <h2>Cost Breakdown (Today)</h2>
          <button type="button" className="btn btn--ghost btn--small" onClick={fetchBreakdown} disabled={status === 'loading'}>
            {status === 'loading' ? 'Refreshing…' : 'Refresh'}
          </button>
        </header>

        {status === 'loading' && !breakdown && (
          <p className="budget-history-loading" role="status">Loading breakdown…</p>
        )}

        {status === 'error' && error && (
          <div className="budget-history-error" role="alert">{error}</div>
        )}

        {breakdown && (
          <>
            <div className="budget-history-summary">
              <span><strong>{formatUSD(breakdown.total_usd)}</strong> total across <strong>{breakdown.event_count}</strong> API calls today</span>
            </div>

            <div className="budget-history-tables">
              {/* By Pipeline */}
              <div className="budget-history-table-card">
                <h3>By Pipeline</h3>
                {breakdown.by_pipeline.length === 0 ? (
                  <p className="text--muted">No cost data yet.</p>
                ) : (
                  <table className="data-table">
                    <thead><tr><th>Pipeline</th><th>Calls</th><th>Cost</th></tr></thead>
                    <tbody>
                      {breakdown.by_pipeline.map((e) => (
                        <tr key={e.key}><td><code>{e.key}</code></td><td>{e.count}</td><td>{formatUSD(e.cost_usd)}</td></tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>

              {/* By Stage */}
              <div className="budget-history-table-card">
                <h3>By Stage</h3>
                {breakdown.by_stage.length === 0 ? (
                  <p className="text--muted">No cost data yet.</p>
                ) : (
                  <table className="data-table">
                    <thead><tr><th>Stage</th><th>Calls</th><th>Cost</th></tr></thead>
                    <tbody>
                      {breakdown.by_stage.map((e) => (
                        <tr key={e.key}><td><code>{e.key}</code></td><td>{e.count}</td><td>{formatUSD(e.cost_usd)}</td></tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>

              {/* By Provider */}
              <div className="budget-history-table-card">
                <h3>By Provider</h3>
                {breakdown.by_provider.length === 0 ? (
                  <p className="text--muted">No cost data yet.</p>
                ) : (
                  <table className="data-table">
                    <thead><tr><th>Provider</th><th>Calls</th><th>Cost</th></tr></thead>
                    <tbody>
                      {breakdown.by_provider.map((e) => (
                        <tr key={e.key}><td><code>{e.key}</code></td><td>{e.count}</td><td>{formatUSD(e.cost_usd)}</td></tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
          </>
        )}
      </section>
    </div>
  )
}

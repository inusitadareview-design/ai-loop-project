import { useCallback, useEffect, useState } from 'react'
import BudgetCard from './BudgetCard'
import './BudgetHistoryArea.css'

interface CostBreakdownEntry {
  key: string
  cost_usd: number
  count: number
}

interface DailyHistoryEntry {
  day: string
  call_count: number
  total_tokens: number
  total_cost_usd: number
}

interface CostBreakdown {
  by_pipeline: CostBreakdownEntry[]
  by_stage: CostBreakdownEntry[]
  by_provider: CostBreakdownEntry[]
  daily_history: DailyHistoryEntry[]
  total_usd: number
  event_count: number
}

type LoadStatus = 'idle' | 'loading' | 'ok' | 'error'

function formatUSD(n: number): string {
  return `$${n.toFixed(4)}`
}


/** Inline SVG sparkline showing token usage over time */
function TokenSparkline({ data }: { data: DailyHistoryEntry[] }) {
  if (data.length === 0) return null

  const maxTokens = Math.max(1, ...data.map(d => d.total_tokens))
  const w = 280
  const h = 48
  const padding = 4

  const points = data.map((d, i) => {
    const x = padding + (i / (data.length - 1 || 1)) * (w - padding * 2)
    const y = h - padding - (d.total_tokens / maxTokens) * (h - padding * 2)
    return { x, y, day: d.day, tokens: d.total_tokens, calls: d.call_count }
  })

  const pathD = points.map((p, i) => `${i === 0 ? 'M' : 'L'} ${p.x} ${p.y}`).join(' ')

  return (
    <div className="budget-history-sparkline">
      <div className="sparkline-header">
        <h3>Token Usage (Last 7 Days)</h3>
        <span className="sparkline-total">
          {data.reduce((sum, d) => sum + d.total_tokens, 0).toLocaleString()} tokens
        </span>
      </div>
      <svg viewBox={`0 0 ${w} ${h}`} className="sparkline-svg" aria-label="Token usage sparkline">
        <path d={pathD} fill="none" stroke="var(--chart-1)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
        {points.map((p, i) => (
          <circle key={i} cx={p.x} cy={p.y} r="3" fill="var(--chart-1)">
            <title>{p.day}: {p.tokens.toLocaleString()} tokens ({p.calls} calls)</title>
          </circle>
        ))}
      </svg>
      <div className="sparkline-labels">
        {data.length > 0 && <span>{data[0].day.slice(5)}</span>}
        {data.length > 0 && <span>{data[data.length - 1].day.slice(5)}</span>}
      </div>
    </div>
  )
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

            <TokenSparkline data={breakdown.daily_history || []} />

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

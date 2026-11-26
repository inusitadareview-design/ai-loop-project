import { useCallback, useEffect, useState } from 'react'
import { useAPI } from '../hooks/useAPI'

interface BudgetData {
  daily_limit_usd: number
  spent_usd: number
  remaining_usd: number
}

type LoadStatus = 'loading' | 'ok' | 'error'
type UsageLevel = 'safe' | 'caution' | 'critical'

const POLL_INTERVAL_MS = 30_000 // 30 seconds

// Classification thresholds. Identical to the previous linear-bar logic so
// this increment stays a pure visual change (R2 baseline preserved).
// NOTE: Sprint 17e-p4 defines the budget ALERT at 80% — aligning these
// thresholds is a registered decision, not part of 19f-p1b.
const CAUTION_THRESHOLD = 50
const CRITICAL_THRESHOLD = 90
const GAUGE_TICKS = [CAUTION_THRESHOLD, CRITICAL_THRESHOLD]

// Semicircular gauge geometry (SVG user units).
const GAUGE_CX = 100
const GAUGE_CY = 100
const GAUGE_R = 84
const GAUGE_PATH = 'M 16 100 A 84 84 0 0 1 184 100'

/**
 * Coerce an API numeric field to a finite number.
 * `?? 0` is NOT enough: NaN ?? 0 stays NaN, and `undefined <= 0` is false,
 * so a partial payload used to slip past the guard and render "NaN%" (G5.1).
 */
function toFinite(value: number | undefined | null): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

/** Point on the gauge arc at a given usage percentage and radius. */
function gaugePoint(percent: number, radius: number): { x: number; y: number } {
  const theta = Math.PI * (1 - percent / 100)
  return {
    x: GAUGE_CX + radius * Math.cos(theta),
    y: GAUGE_CY - radius * Math.sin(theta),
  }
}

// Real hue travel per level, all theme-aware tokens (no hardcoded hex).
const GAUGE_STOPS: Record<UsageLevel, [string, string]> = {
  safe: ['var(--color-telemetry)', 'var(--color-success)'],
  caution: ['var(--color-signal)', 'var(--color-warning)'],
  critical: ['var(--color-warning)', 'var(--color-error)'],
}

export default function BudgetCard() {
  const [status, setStatus] = useState<LoadStatus>('loading')
  const [data, setData] = useState<BudgetData | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { getBudget } = useAPI()

  const fetchBudget = useCallback(async () => {
    try {
      const result = await getBudget()
      setData(result)
      setStatus('ok')
      setError(null)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load budget')
      setStatus('error')
    }
  }, [getBudget])

  // Initial load + polling every 30 seconds
  useEffect(() => {
    fetchBudget()
    const interval = setInterval(fetchBudget, POLL_INTERVAL_MS)
    return () => clearInterval(interval)
  }, [fetchBudget])

  const getProgressInfo = (): { pct: number; level: UsageLevel } => {
    const limit = toFinite(data?.daily_limit_usd)
    const spent = toFinite(data?.spent_usd)

    if (!data || limit <= 0) {
      return { pct: 0, level: 'safe' }
    }

    const pct = (spent / limit) * 100
    const clamped = Math.min(100, Math.max(0, pct))

    let level: UsageLevel = 'safe'
    if (pct >= CRITICAL_THRESHOLD) level = 'critical'
    else if (pct >= CAUTION_THRESHOLD) level = 'caution'

    return { pct: clamped, level }
  }

  const { pct, level } = getProgressInfo()
  const [stopFrom, stopTo] = GAUGE_STOPS[level]

  const formatUSD = (n: number | undefined): string => `$${toFinite(n).toFixed(2)}`

  return (
    <section className="budget-card" aria-label="Daily budget">
      <header className="budget-card-header">
        <h2 className="budget-card-title">Daily Budget</h2>
        <span className={`status-indicator status-indicator--${status}`} />
      </header>

      {status === 'loading' && !data && (
        <div className="budget-card-loading" role="status">Loading budget...</div>
      )}

      {status === 'error' && !data && (
        <div className="budget-card-error" role="alert">
          <p>{error}</p>
          <button
            type="button"
            className="btn btn--secondary btn--small"
            onClick={fetchBudget}
          >
            Retry
          </button>
        </div>
      )}

      {data && (
        <>
          <div className="budget-card-body">
            <div className="budget-card-stats">
              <div className="budget-stat">
                <span className="budget-stat-label">Daily Limit</span>
                <span className="budget-stat-value">
                  {formatUSD(data.daily_limit_usd)}
                </span>
              </div>
              <div className="budget-stat">
                <span className="budget-stat-label">Spent Today</span>
                <span className="budget-stat-value budget-stat-value--spent">
                  {formatUSD(data.spent_usd)}
                </span>
              </div>
              <div className="budget-stat">
                <span className="budget-stat-label">Remaining</span>
                <span className="budget-stat-value budget-stat-value--remaining">
                  {formatUSD(data.remaining_usd)}
                </span>
              </div>
            </div>

            {/* Semicircular usage gauge. pathLength=100 normalises the arc so
                stroke-dashoffset is literally "percent remaining" — no float
                math, and directly assertable in tests. */}
            <div
              className={`budget-gauge budget-gauge--${level}`}
              role="progressbar"
              aria-label="Daily budget usage"
              aria-valuenow={Math.round(pct)}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuetext={`${pct.toFixed(1)}% of daily budget used`}
            >
              <svg
                className="budget-gauge-svg"
                viewBox="0 0 200 118"
                aria-hidden="true"
                focusable="false"
              >
                <defs>
                  <linearGradient id="budget-gauge-gradient" x1="0" y1="0" x2="1" y2="0">
                    <stop offset="0%" stopColor={stopFrom} />
                    <stop offset="100%" stopColor={stopTo} />
                  </linearGradient>
                </defs>

                <path className="budget-gauge-track" d={GAUGE_PATH} />

                <path
                  className="budget-gauge-value"
                  d={GAUGE_PATH}
                  pathLength={100}
                  stroke="url(#budget-gauge-gradient)"
                  strokeDasharray={100}
                  strokeDashoffset={100 - pct}
                  strokeLinecap={pct > 0 ? 'round' : 'butt'}
                />

                {GAUGE_TICKS.map((tick) => {
                  const inner = gaugePoint(tick, GAUGE_R - 11)
                  const outer = gaugePoint(tick, GAUGE_R + 11)
                  return (
                    <line
                      key={tick}
                      className="budget-gauge-tick"
                      x1={inner.x}
                      y1={inner.y}
                      x2={outer.x}
                      y2={outer.y}
                    />
                  )
                })}

                <text className="budget-gauge-caption" x="100" y="66">USAGE</text>
                <text className="budget-gauge-number" x="100" y="94">
                  {pct.toFixed(1)}%
                </text>
              </svg>
            </div>
          </div>

          <div className="budget-card-footer">
            <small>{pct.toFixed(1)}% of daily budget used</small>
          </div>
        </>
      )}
    </section>
  )
}
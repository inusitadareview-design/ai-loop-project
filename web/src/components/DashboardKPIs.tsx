import { useMemo } from 'react'
import type { PipelineSummary } from './PipelineCard'
import type { WSEvent } from '../hooks/useWebSocket'
import './DashboardKPIs.css'

interface DashboardKPIsProps {
  pipelines: PipelineSummary[]
  liveEvents: WSEvent[]
  schedulerEnabled: boolean
  draftCount: number
}

/** Inline SVG sparkline from event timestamps over the last N hours. */
function Sparkline({ events, hours = 6, color = 'var(--chart-1)' }: { events: WSEvent[]; hours?: number; color?: string }) {
  const points = useMemo(() => {
    const now = Date.now()
    const windowMs = hours * 60 * 60 * 1000
    const bucketCount = 12
    const bucketSize = windowMs / bucketCount
    const buckets = new Array(bucketCount).fill(0)

    for (const ev of events) {
      try {
        const ts = new Date(ev.timestamp).getTime()
        const age = now - ts
        if (age >= 0 && age < windowMs) {
          const idx = Math.min(bucketCount - 1, Math.floor(age / bucketSize))
          // Reverse: oldest bucket first
          buckets[bucketCount - 1 - idx]++
        }
      } catch { /* skip invalid timestamps */ }
    }

    const max = Math.max(1, ...buckets)
    const w = 120
    const h = 32
    return buckets.map((v, i) => {
      const x = (i / (bucketCount - 1)) * w
      const y = h - (v / max) * h
      return `${x},${y}`
    }).join(' ')
  }, [events, hours])

  return (
    <svg className="kpi-sparkline" viewBox="0 0 120 32" aria-hidden="true" focusable="false">
      <polyline points={points} fill="none" stroke={color} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

export default function DashboardKPIs({
  pipelines,
  liveEvents,  schedulerEnabled,
  draftCount,
}: DashboardKPIsProps) {
  const activeRuns = useMemo(() => {
    return liveEvents.filter((e) => e.type?.includes('started') && !e.type?.includes('completed')).length
  }, [liveEvents])


  return (
    <section className="dashboard-kpis" aria-label="Key performance indicators">
      <div className="kpi-card">
        <span className="kpi-label">Pipelines</span>
        <span className="kpi-value">{pipelines.length}</span>
        <Sparkline events={liveEvents} color="var(--chart-1)" />
      </div>

      <div className="kpi-card">
        <span className="kpi-label">Active Runs</span>
        <span className="kpi-value">{activeRuns}</span>
        <Sparkline events={liveEvents.filter(e => e.type?.includes('started'))} color="var(--chart-2)" />
      </div>

      <div className="kpi-card">
        <span className="kpi-label">Drafts Pending</span>
        <span className="kpi-value">{draftCount}</span>
      </div>

      <div className="kpi-card">
        <span className="kpi-label">Scheduler</span>
        <span className={`kpi-value kpi-value--${schedulerEnabled ? 'on' : 'off'}`}>
          {schedulerEnabled ? 'ON' : 'OFF'}
        </span>
      </div>


    </section>
  )
}

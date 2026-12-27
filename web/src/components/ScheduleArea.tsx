import { useCallback, useEffect, useState, useMemo } from 'react'
import { useAPI } from '../hooks/useAPI'
import type { ScheduleStatus, ScheduledPipeline } from '../types/pipeline'
import CronJobManager from './CronJobManager'
import './ScheduleArea.css'

type LoadStatus = 'idle' | 'loading' | 'ok' | 'error'


/** Visual calendar showing next 7 days of scheduled executions */
function NextFireCalendar({ pipelines }: { pipelines: ScheduledPipeline[] }) {
  const days = useMemo(() => {
    const result = []
    const now = new Date()
    for (let i = 0; i < 7; i++) {
      const d = new Date(now)
      d.setDate(d.getDate() + i)
      result.push({
        date: d,
        dateStr: d.toISOString().split('T')[0],
        dayName: d.toLocaleDateString('en-US', { weekday: 'short' }),
        dayNum: d.getDate(),
      })
    }
    return result
  }, [])

  const getExecutionsForDay = (dayDate: Date): ScheduledPipeline[] => {
    return pipelines.filter(p => {
      if (!p.next_execution || !p.enabled) return false
      const nextDate = new Date(p.next_execution)
      return nextDate.toISOString().split('T')[0] === dayDate.toISOString().split('T')[0]
    })
  }

  return (
    <section className="schedule-calendar" aria-label="Next 7 days schedule">
      <h2 className="schedule-calendar-title">Next 7 Days</h2>
      <div className="schedule-calendar-grid">
        {days.map((day) => {
          const executions = getExecutionsForDay(day.date)
          return (
            <div key={day.dateStr} className={`schedule-calendar-day ${executions.length > 0 ? 'schedule-calendar-day--active' : ''}`}>
              <div className="schedule-calendar-day-header">
                <span className="schedule-calendar-day-name">{day.dayName}</span>
                <span className="schedule-calendar-day-num">{day.dayNum}</span>
              </div>
              {executions.length === 0 ? (
                <div className="schedule-calendar-empty">—</div>
              ) : (
                <ul className="schedule-calendar-executions">
                  {executions.map((p) => (
                    <li key={p.name} className="schedule-calendar-execution">
                      <code>{p.name}</code>
                      <span className="schedule-calendar-time">
                        {new Date(p.next_execution).toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' })}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )
        })}
      </div>
    </section>
  )
}

export default function ScheduleArea() {
  const [status, setStatus] = useState<LoadStatus>('idle')
  const [scheduleStatus, setScheduleStatus] = useState<ScheduleStatus | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { getScheduleStatus } = useAPI()

  const refresh = useCallback(() => {
    setStatus('loading')
    setError(null)
    getScheduleStatus()
      .then((data) => {
        setScheduleStatus(data)
        setStatus('ok')
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : 'Failed to load schedule status')
        setStatus('error')
      })
  }, [getScheduleStatus])

  useEffect(() => {
    refresh()
  }, [refresh])

  return (
    <div className="schedule-area">
      {/* Global scheduler state banner (P5) */}
      <section className="schedule-area-global" aria-label="Global scheduler state">
        {status === 'loading' && !scheduleStatus && (
          <p className="schedule-area-loading" role="status">Loading scheduler state…</p>
        )}

        {status === 'error' && error && (
          <div className="schedule-area-error" role="alert">
            <p>{error}</p>
            <button type="button" className="btn btn--secondary btn--small" onClick={refresh}>
              Retry
            </button>
          </div>
        )}

        {status === 'ok' && scheduleStatus && (
          <div className={`schedule-area-banner ${scheduleStatus.enabled ? 'schedule-area-banner--on' : 'schedule-area-banner--off'}`}>
            <div className="schedule-area-banner-icon" aria-hidden="true">
              {scheduleStatus.enabled ? '⏱️' : '⏸️'}
            </div>
            <div className="schedule-area-banner-content">
              <h3 className="schedule-area-banner-title">
                Scheduler is {scheduleStatus.enabled ? 'ON' : 'OFF'}
              </h3>
              <p className="schedule-area-banner-message">
                {scheduleStatus.enabled
                  ? `Scheduled pipelines will fire according to their cron expressions. Timezone: ${scheduleStatus.timezone}.`
                  : 'No scheduled runs will fire. The scheduler is disabled globally. Enable it in settings.yaml to activate scheduled pipelines.'}
              </p>
            </div>
          </div>
        )}
      </section>

      {/* Next-fire calendar */}
      {scheduleStatus && (
        <NextFireCalendar pipelines={scheduleStatus.pipelines} />
      )}

      {/* Per-pipeline schedule list (existing CronJobManager) */}
      {/* On error the banner above is the only report: the list reads the same endpoint. */}
      {status !== 'error' && (
        <section className="schedule-area-list" aria-label="Per-pipeline schedules">
          <CronJobManager globalEnabled={scheduleStatus?.enabled} />
        </section>
      )}
    </div>
  )
}

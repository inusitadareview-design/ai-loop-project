import { useCallback, useEffect, useState } from 'react'
import { useAPI } from '../hooks/useAPI'
import type { ScheduleStatus } from '../types/pipeline'
import CronJobManager from './CronJobManager'
import './ScheduleArea.css'

type LoadStatus = 'idle' | 'loading' | 'ok' | 'error'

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

      {/* Per-pipeline schedule list (existing CronJobManager) */}
      <section className="schedule-area-list" aria-label="Per-pipeline schedules">
        <CronJobManager globalEnabled={scheduleStatus?.enabled} />
      </section>
    </div>
  )
}

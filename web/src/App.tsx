import { useCallback, useEffect, useMemo, useState } from 'react'
import './App.css'
import PipelineCard, { type PipelineSummary } from './components/PipelineCard'
import MemoryViewer from './components/MemoryViewer'
import { useWebSocket, getWsUrl, type WSEvent } from './hooks/useWebSocket'
import DraftList from './components/DraftList'
import DraftsArea from './components/DraftsArea'
import DraftReview, { type Draft } from './components/DraftReview'
import { ToastContainer, type ToastData } from './components/Toast'
import { useAPI } from './hooks/useAPI'
import BudgetCard from './components/BudgetCard'
import DashboardKPIs from './components/DashboardKPIs'
import BudgetHistoryArea from './components/BudgetHistoryArea'
import PipelineEditor from './components/PipelineEditor'
import type { Pipeline } from './types/pipeline'
import CronJobManager from './components/CronJobManager'
import { ThemeToggle } from './components/ThemeToggle'
import { useTheme } from './hooks/useTheme'
import ActivityFeed from './components/ActivityFeed'
import { ConsoleSidebar, ROUTE_TITLES } from './components/ConsoleSidebar'
import { useHashRoute } from './hooks/useHashRoute'
import RunInspector from './components/RunInspector'
import PipelineDetailArea from './components/PipelineDetailArea'
import ScheduleArea from './components/ScheduleArea'
import SecretsPanel from './components/SecretsPanel'
import SettingsPanel from './components/SettingsPanel'

type LoadStatus = 'loading' | 'ok' | 'error'

function App() {
  const [pipelines, setPipelines] = useState<PipelineSummary[]>([])
  const [status, setStatus] = useState<LoadStatus>('loading')
  const [error, setError] = useState<string | null>(null)
  const [version, setVersion] = useState<string>('')
  const [viewerPipeline, setViewerPipeline] = useState<string | null>(null)
  const [liveEvents, setLiveEvents] = useState<WSEvent[]>([])
  const [draftRefresh, setDraftRefresh] = useState(0)
  const [reviewDraft, setReviewDraft] = useState<Draft | null>(null)
  const [kpiSchedulerEnabled, setKpiSchedulerEnabled] = useState(false)
  const [kpiDraftCount, setKpiDraftCount] = useState(0)
  const [toasts, setToasts] = useState<ToastData[]>([])
  const { listPipelines } = useAPI()
  const [editorMode, setEditorMode] = useState<'closed' | 'create' | 'edit'>('closed')
  const [editingPipeline, setEditingPipeline] = useState<Pipeline | null>(null)
  const { theme, toggleTheme } = useTheme()
  const { route, navigate } = useHashRoute()
  const [navOpen, setNavOpen] = useState(false)

  const closeNav = useCallback(() => setNavOpen(false), [])

  const addToast = useCallback((type: ToastData['type'], message: string) => {
    const id = Date.now() + Math.random()
    setToasts((prev) => [...prev.slice(-4), { id, type, message }])
  }, [])

  const dismissToast = useCallback((id: number) => {
    setToasts((prev) => prev.filter((t) => t.id !== id))
  }, [])

  const fetchPipelines = useCallback(() => {
    listPipelines()
      .then((data: PipelineSummary[]) => {
        setPipelines(data)
        setStatus('ok')
      })
      .catch((err) => {
        setError(err.message)
        setStatus('error')
      })
  }, [listPipelines])

  const handleCreatePipeline = useCallback(() => {
    setEditorMode('create')
    setEditingPipeline(null)
  }, [])

  const handleEditPipeline = useCallback(async (name: string) => {
    try {
      const response = await fetch(`/api/v1/pipelines/${encodeURIComponent(name)}`)

      // Sprint 15 hotfix-2: verify HTTP status before parsing JSON (G5.1)
      if (!response.ok) {
        let errorMsg = `HTTP ${response.status}`
        try {
          const body = await response.json()
          if (body?.error) errorMsg = body.error
        } catch {
          // ignore JSON parse error, use HTTP status
        }
        throw new Error(errorMsg)
      }

      const detail = await response.json()

      // Sprint 15 hotfix-2: validate required fields before accepting as Pipeline
      if (!detail || typeof detail !== 'object' || !detail.name || !Array.isArray(detail.stages)) {
        throw new Error('Invalid pipeline data received from server')
      }

      setEditingPipeline(detail as Pipeline)
      setEditorMode('edit')
    } catch (err) {
      // G5.1: show user-friendly error, do NOT open editor with invalid data
      addToast('error', `Failed to load pipeline "${name}": ${err instanceof Error ? err.message : 'unknown error'}`)
      setEditingPipeline(null)
      setEditorMode('closed')
    }
  }, [addToast])

  const handleEditorClose = useCallback(() => {
    setEditorMode('closed')
    setEditingPipeline(null)
  }, [])

  const handleWsMessage = useCallback((event: WSEvent) => {
    setLiveEvents((prev) => [event, ...prev].slice(0, 100))
    if (
      event.type === 'pipeline_completed' ||
      event.type === 'pipeline_failed' ||
      event.type === 'pipeline_paused'
    ) {
      fetchPipelines()
    }
    if (event.type === 'pipeline_completed' || event.type.startsWith('draft_')) {
      setDraftRefresh((n) => n + 1)
    }

    switch (event.type) {
      case 'draft_created':
        addToast('info', `New draft created: ${event.payload?.pipeline ?? 'unknown'}`)
        break
      case 'draft_approved':
        addToast('success', `Draft approved: ${event.payload?.pipeline ?? 'unknown'}`)
        break
      case 'draft_rejected':
        addToast('error', `Draft rejected: ${event.payload?.pipeline ?? 'unknown'}`)
        break
    }
  }, [fetchPipelines])

  const ws = useWebSocket({ url: getWsUrl(), onMessage: handleWsMessage })

  useEffect(() => {
    fetch('/version')
      .then((r) => r.json())
      .then((data) => setVersion(data.version ?? ''))
      .catch(() => setVersion('unknown'))

    fetchPipelines()
  }, [fetchPipelines])

  // Fetch KPI data for dashboard
  useEffect(() => {
    const fetchKPIs = async () => {
      try {
        const [scheduleRes, draftsRes] = await Promise.allSettled([
          fetch('/api/v1/schedule/status'),
          fetch('/api/v1/drafts'),
        ])
        if (scheduleRes.status === 'fulfilled' && scheduleRes.value.ok) {
          const s = await scheduleRes.value.json()
          setKpiSchedulerEnabled(s.enabled ?? false)
        }
        if (draftsRes.status === 'fulfilled' && draftsRes.value.ok) {
          const d = await draftsRes.value.json()
          setKpiDraftCount(Array.isArray(d) ? d.length : 0)
        }
      } catch { /* KPIs are best-effort */ }
    }
    fetchKPIs()
    const interval = setInterval(fetchKPIs, 30_000)
    return () => clearInterval(interval)
  }, [])

  const pipelineCountLabel =
    pipelines.length === 1 ? '1 pipeline' : `${pipelines.length} pipelines`

  // Live provider-call signal for the Run Inspector. Counting only http_*
  // events keeps unrelated broadcasts from triggering a log refresh.
  const httpEventCount = useMemo(
    () => liveEvents.filter((e) => e.type.startsWith('http_')).length,
    [liveEvents],
  )
  
  // Shared blocks. Rendered by at most one route at a time, so no text node
  // is ever duplicated in the DOM (keeps role/text queries unambiguous).
  const errorMessage = status === 'error' && error && (
    <div className="error-message">
      Failed to load pipelines: {error}. Make sure the Go backend is running
      on <code>http://127.0.0.1:8080</code>.
    </div>
  )

  const pipelineToolbar = status === 'ok' && (
    <div className="page-toolbar">
      <p className="page-toolbar-count">
        {pipelines.length === 0
          ? 'No pipelines yet. Create your first one to get started.'
          : pipelineCountLabel}
      </p>
      <button type="button" className="btn btn--primary" onClick={handleCreatePipeline}>
        + Create pipeline
      </button>
    </div>
  )

  const pipelineGrid = pipelines.length > 0 && (
    <div className="pipelines-grid">
      {pipelines.map((p) => (
        <PipelineCard
          key={p.name}
          pipeline={p}
          onUpdate={fetchPipelines}
          onViewMemory={setViewerPipeline}
          onEdit={handleEditPipeline}
        />
      ))}
    </div>
  )

  const pipelineEmpty = status === 'ok' && pipelines.length === 0 && (
    <div className="empty-state">
      <h2 className="empty-state-title">No pipelines found</h2>
      <p>Click "Create pipeline" above to build your first autonomous AI workflow visually.</p>
    </div>
  )

  return (
    <div className="console">
      <ConsoleSidebar
        route={route}
        onNavigate={navigate}
        open={navOpen}
        onClose={closeNav}
        version={version}
        connected={status === 'ok'}
      />

      <div className="console-main">
        <header className="console-topbar">
          <button
            type="button"
            className="console-burger"
            onClick={() => setNavOpen(true)}
            aria-label="Open navigation"
            aria-expanded={navOpen}
          >
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none"
                 stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
              <path d="M4 7h16M4 12h16M4 17h16" />
            </svg>
          </button>

          <h2 className="console-page-title">{ROUTE_TITLES[route]}</h2>

          <span className={`status-badge status-badge--${status}`}>
            <span className="status-indicator" />
            {status === 'loading' && 'Loading...'}
            {status === 'ok' && (
              <>
                Connected
                {version && <span className="status-badge-version"> · v{version}</span>}
              </>
            )}
            {status === 'error' && 'Disconnected'}
          </span>

          {/* In-flow, not fixed: a fixed toggle at the viewport corner always
              collides with a full-width topbar, and its z-index 30 painted over
              the status badge. As a flex child it can never overlap, and it sits
              below every modal without needing a z-index at all. */}
          <ThemeToggle theme={theme} onToggle={toggleTheme} />
        </header>

        <div className={route === 'dashboard' ? 'app console-content console-content--dashboard' : 'app console-content'}>
          {route === 'dashboard' && (
            <>
              <DashboardKPIs
                pipelines={pipelines}
                liveEvents={liveEvents}
                schedulerEnabled={kpiSchedulerEnabled}
                draftCount={kpiDraftCount}
              />
              <BudgetCard />
              <DraftList onOpenDraft={setReviewDraft} refreshSignal={draftRefresh} />
              <ActivityFeed events={liveEvents} />
              {status === 'ok' && <CronJobManager />}
              {errorMessage}
              {pipelineToolbar}
              {pipelineEmpty}
              {pipelineGrid}
            </>
          )}

          {route === 'pipelines' && (
            <>
              {errorMessage}
              <PipelineDetailArea
                pipelines={pipelines}
                onUpdate={fetchPipelines}
                onViewMemory={(name: string) => { setViewerPipeline(name) }}
                onEdit={handleEditPipeline}
              />
            </>
          )}

          {route === 'runs' && (
            <RunInspector pipelines={pipelines} liveEventCount={liveEvents.length} httpEventCount={httpEventCount} />
          )}

          {route === 'drafts' && (
            <DraftsArea refreshSignal={draftRefresh} />
          )}

          {route === 'schedule' && (
            status === 'ok'
              ? <ScheduleArea />
              : <div className="empty-state">
                  <h2 className="empty-state-title">Schedule unavailable</h2>
                  <p>The backend must be connected to read the scheduler state.</p>
                </div>
          )}

          {route === 'budget' && <BudgetHistoryArea />}

          {route === 'settings' && <SettingsPanel />}
          {route === 'settings' && <SecretsPanel />}
        </div>
      </div>

      {/* Overlays live at the console root so they work from any route. */}
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />

      <DraftReview
        draft={reviewDraft}
        onClose={() => setReviewDraft(null)}
        onActionComplete={() => setDraftRefresh((n) => n + 1)}
      />

      {editorMode !== 'closed' && (
        <PipelineEditor
          pipeline={editingPipeline}
          onClose={handleEditorClose}
          onSaved={fetchPipelines}
        />
      )}

      <MemoryViewer
        pipelineName={viewerPipeline}
        wsStatus={ws.status}
        liveEvents={liveEvents}
        onClose={() => setViewerPipeline(null)}
      />
    </div>
  )
}

export default App
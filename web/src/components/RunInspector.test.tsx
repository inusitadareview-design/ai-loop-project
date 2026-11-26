import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import RunInspector from './RunInspector'
import type { PipelineSummary } from '../hooks/useAPI'

const { mockListRuns, mockGetRun, mockGetLogs } = vi.hoisted(() => ({
  mockListRuns: vi.fn(),
  mockGetRun: vi.fn(),
  mockGetLogs: vi.fn(),
}))

vi.mock('../hooks/useRunsAPI', () => ({
  useRunsAPI: () => ({
    listRuns: mockListRuns,
    getRun: mockGetRun,
    getLogs: mockGetLogs,
  }),
}))

const pipelines: PipelineSummary[] = [
  { name: 'news_blog', description: '', scheduled: true, stages_count: 5, locked: false, paused: false },
]

const run = {
  id: 'r1', pipeline: 'news_blog', status: 'completed' as const,
  started_at: 1700000000, finished_at: 1700000030,
  duration_seconds: 30, stages: 2, cost_usd: 0.0043,
}

const detail = {
  ...run,
  events: [
    { id: 'e1', type: 'pipeline_started', timestamp: 1700000000 },
    { id: 'e2', stage_id: 'fetch_news', type: 'stage_completed', timestamp: 1700000010 },
    { id: 'e3', stage_id: 'write_article', type: 'stage_completed', timestamp: 1700000025 },
    { id: 'e4', type: 'pipeline_completed', timestamp: 1700000030 },
  ],
}

const logsBody = {
  file: 'data/logs/ai_loop.log',
  lines: [{
    time: '2026-11-19T21:02:06-03:00', level: 'info', event: 'http_response',
    provider: 'omniroute', method: 'POST', response_status: 200,
    response_latency_ms: 5241, request_tokens_est: 4341,
  }],
  returned: 1, scanned_lines: 12, window_bytes: 1048576,
  truncated: false, body_included: false, filters: {},
}

const RUN_ROW = 'Completed · 30s · 2 stages'

describe('RunInspector', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockListRuns.mockResolvedValue([run])
    mockGetRun.mockResolvedValue(detail)
    mockGetLogs.mockResolvedValue(logsBody)
  })

  it('lists runs for the first pipeline', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    expect(await screen.findByText(RUN_ROW)).toBeInTheDocument()
    await waitFor(() => expect(mockListRuns).toHaveBeenCalledWith('news_blog'))
  })

  it('shows micro-costs instead of rounding them to zero', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    expect(await screen.findByText('$0.0043')).toBeInTheDocument()
  })

  it('loads the selected run and lists its distinct stages', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    fireEvent.click(await screen.findByText(RUN_ROW))
    await waitFor(() => expect(mockGetRun).toHaveBeenCalledWith('news_blog', 'r1'))
    expect(await screen.findByText('fetch_news')).toBeInTheDocument()
    expect(screen.getByText('write_article')).toBeInTheDocument()
  })

  it('renders provider, status, latency and tokens in the terminal', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    fireEvent.click(await screen.findByText(RUN_ROW))
    expect(await screen.findByText('omniroute')).toBeInTheDocument()
    // Testing Library collapses whitespace in the NODE text but compares a
    // string matcher literally, so a double-spaced needle can never match.
    // The component joins fields with two spaces for terminal alignment.
    expect(screen.getByText(/POST\s+200\s+5241ms\s+4341\s+tok/)).toBeInTheDocument()
  })

  it('requests bodies only when the toggle is pressed', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    fireEvent.click(await screen.findByText(RUN_ROW))

    // The toggles mount only after the run detail resolves.
    const bodies = await screen.findByRole('button', { name: 'Bodies' })
    await waitFor(() => expect(mockGetLogs).toHaveBeenCalled())
    expect(mockGetLogs.mock.calls[0][0].includeBody).toBe(false)

    fireEvent.click(bodies)
    await waitFor(() => {
      const last = mockGetLogs.mock.calls[mockGetLogs.mock.calls.length - 1][0]
      expect(last.includeBody).toBe(true)
    })
  })

  it('filters to errors only on demand', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    fireEvent.click(await screen.findByText(RUN_ROW))

    // findByRole, not getByRole: the detail pane is still the placeholder
    // until getRun resolves, so a synchronous query finds no toggle.
    const errorsToggle = await screen.findByRole('button', { name: 'Errors only' })
    fireEvent.click(errorsToggle)

    await waitFor(() => {
      const last = mockGetLogs.mock.calls[mockGetLogs.mock.calls.length - 1][0]
      expect(last.level).toBe('error')
    })
  })

  it('surfaces a run-list failure', async () => {
    mockListRuns.mockRejectedValue(new Error('backend offline'))
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    expect(await screen.findByText('backend offline')).toBeInTheDocument()
  })

  it('shows an honest empty state when there are no runs', async () => {
    mockListRuns.mockResolvedValue([])
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    expect(await screen.findByText(/No runs recorded for this pipeline yet/)).toBeInTheDocument()
  })

  it('shows a create hint when there are no pipelines at all', () => {
    render(<RunInspector pipelines={[]} liveEventCount={0} />)
    expect(screen.getByText('No pipelines to inspect')).toBeInTheDocument()
    expect(mockListRuns).not.toHaveBeenCalled()
  })
})
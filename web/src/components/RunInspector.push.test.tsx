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
    { id: 'e2', stage_id: 'write_article', type: 'stage_completed', timestamp: 1700000025 },
    { id: 'e3', type: 'pipeline_completed', timestamp: 1700000030 },
  ],
}

const logsBody = {
  file: 'data/logs/ai_loop.log',
  lines: [{
    time: '2026-11-19T15:59:42-03:00', level: 'info', event: 'http_response',
    provider: 'omniroute', method: 'POST', response_status: 200,
    response_latency_ms: 1778, request_tokens_est: 1725,
  }],
  returned: 1, matched_total: 224, scanned_lines: 2835, window_bytes: 1048576,
  truncated: true, body_included: false, filters: {},
}

const RUN_ROW = 'Completed · 30s · 2 stages'

async function openDetail() {
  fireEvent.click(await screen.findByText(RUN_ROW))
  return screen.findByRole('button', { name: 'Live' })
}

/** The run-list button reads "Refreshing…" while loading and "Refresh" once
    every state update has landed. Waiting on that label is deterministic;
    a sleep or a microtask count lets promise resolutions escape act. */
async function settleRunList() {
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeInTheDocument()
  )
}

describe('RunInspector — push-driven refresh (21b p4)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockListRuns.mockResolvedValue([run])
    mockGetRun.mockResolvedValue(detail)
    mockGetLogs.mockResolvedValue(logsBody)
  })

  it('refreshes the tail when a live provider call arrives', async () => {
    const { rerender } = render(
      <RunInspector pipelines={pipelines} liveEventCount={0} httpEventCount={0} />
    )
    await openDetail()
    await settleRunList()
    const before = mockGetLogs.mock.calls.length

    rerender(
      <RunInspector pipelines={pipelines} liveEventCount={1} httpEventCount={1} />
    )
    await waitFor(() => expect(mockGetLogs.mock.calls.length).toBeGreaterThan(before))
  })

  it('does not refresh on push while Live is off', async () => {
    const { rerender } = render(
      <RunInspector pipelines={pipelines} liveEventCount={0} httpEventCount={0} />
    )
    const liveToggle = await openDetail()
    await settleRunList()

    fireEvent.click(liveToggle) // Live -> off
    await waitFor(() => expect(screen.getByText('paused')).toBeInTheDocument())
    const before = mockGetLogs.mock.calls.length

    rerender(
      <RunInspector pipelines={pipelines} liveEventCount={1} httpEventCount={1} />
    )
    // The rerender also refetches runs; wait for that to settle so no promise
    // resolution lands outside act (the bare sleep produced 4 warnings).
    await settleRunList()
    expect(mockGetLogs.mock.calls.length).toBe(before)
  })

  it('labels the stream as push while live and paused when off', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} httpEventCount={0} />)
    const liveToggle = await openDetail()
    expect(await screen.findByText('push')).toBeInTheDocument()
    fireEvent.click(liveToggle)
    expect(await screen.findByText('paused')).toBeInTheDocument()
  })

  it('reports matches against the real total, not the scanned line count', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} httpEventCount={0} />)
    await openDetail()
    expect(await screen.findByText(/1 of 224 matches/)).toBeInTheDocument()
    expect(screen.getByText(/2835 lines scanned/)).toBeInTheDocument()
  })

  it('works without the optional push prop', async () => {
    render(<RunInspector pipelines={pipelines} liveEventCount={0} />)
    await openDetail()
    await settleRunList()
    expect(screen.getByText('push')).toBeInTheDocument()
  })
})

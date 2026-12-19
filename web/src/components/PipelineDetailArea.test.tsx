import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import PipelineDetailArea from './PipelineDetailArea'
import type { PipelineSummary } from './PipelineCard'
import type { Pipeline } from '../types/pipeline'

const { mockGetPipeline, mockListRuns } = vi.hoisted(() => ({
  mockGetPipeline: vi.fn(),
  mockListRuns: vi.fn(),
}))

vi.mock('../hooks/useAPI', () => ({
  useAPI: () => ({
    getPipeline: mockGetPipeline,
    runPipeline: vi.fn(),
    resetPipelineFailures: vi.fn(),
    listPipelines: vi.fn(),
    createPipeline: vi.fn(),
    updatePipeline: vi.fn(),
    deletePipeline: vi.fn(),
    getPipelineMemory: vi.fn(),
    listTemplates: vi.fn().mockResolvedValue([]),
  }),
}))

vi.mock('../hooks/useRunsAPI', () => ({
  useRunsAPI: () => ({
    listRuns: mockListRuns,
    getRun: vi.fn(),
    getLogs: vi.fn(),
  }),
}))

const mockPipelines: PipelineSummary[] = [
  { name: 'news_blog', description: 'Tech news pipeline', scheduled: true, cron: '0 8,18 * * *', stages_count: 5, locked: false, paused: false },
  { name: 'changelog', description: 'Release notes', scheduled: false, stages_count: 3, locked: false, paused: false },
]

const mockPipelineDetail: Pipeline = {
  name: 'news_blog',
  description: 'Tech news pipeline',
  schedule: { enabled: true, cron: '0 8,18 * * *' },
  model: { preferred: 'google/gemma-4-31b-it:free', fallbacks: ['meta-llama/llama-3.3-70b-instruct:free'], max_tokens: 8192, temperature: 0.4 },
  stages: [
    { id: 'fetch_news', action: 'web_fetch', output_key: 'news', config: { urls: ['https://example.com/rss'], max_items: 6 } },
    { id: 'plan_sections', action: 'generate', depends_on: ['fetch_news'], output_key: 'plan' },
    { id: 'write_article', action: 'generate', depends_on: ['plan_sections'], output_key: 'post_completo' },
    { id: 'review', action: 'self_review', depends_on: ['write_article'], criteria: ['no_prompt_leak'], output_key: 'post_aprovado' },
    { id: 'publish', action: 'git_publish', depends_on: ['review'], output_key: 'published', config: { repo: 'owner/repo', pat_env: 'GH_PAT' } },
  ],
  limits: { require_review: true, max_cost_per_run_usd: 0, max_retries_per_stage: 3, dead_loop_failures: 3 },
  cache: { enabled: true, ttl_minutes: 240 },
} as unknown as Pipeline

const mockRuns = [
  { id: 'run-1', pipeline: 'news_blog', status: 'completed' as const, started_at: 1702900000, duration_seconds: 25, stages: 5, cost_usd: 0 },
  { id: 'run-2', pipeline: 'news_blog', status: 'failed' as const, started_at: 1702890000, duration_seconds: 12, stages: 3, cost_usd: 0, error: 'output contract failed' },
]

describe('PipelineDetailArea', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockGetPipeline.mockResolvedValue(mockPipelineDetail)
    mockListRuns.mockResolvedValue(mockRuns)
  })

  it('renders grid view by default with pipeline cards', () => {
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    expect(screen.getByText('news_blog')).toBeInTheDocument()
    expect(screen.getByText('changelog')).toBeInTheDocument()
  })

  it('shows detail view when a pipeline card is clicked', async () => {
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    // Click the card wrapper div, not the text inside PipelineCard
    fireEvent.click(await screen.findByTestId('pipeline-card-news_blog'))
    await waitFor(() => {
      expect(screen.getByText('Stages (5)')).toBeInTheDocument()
    })
  })

  it('displays stages from the YAML in the detail view', async () => {
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    fireEvent.click(await screen.findByTestId('pipeline-card-news_blog'))
    await waitFor(() => {
      expect(screen.getByText('fetch_news')).toBeInTheDocument()
      expect(screen.getByText('web_fetch')).toBeInTheDocument()
      expect(screen.getByText('git_publish')).toBeInTheDocument()
    })
  })

  it('shows run history with status and duration', async () => {
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    fireEvent.click(await screen.findByTestId('pipeline-card-news_blog'))
    await waitFor(() => {
      expect(screen.getByText('completed')).toBeInTheDocument()
      expect(screen.getByText('failed')).toBeInTheDocument()
      expect(screen.getByText('25s')).toBeInTheDocument()
    })
  })

  it('returns to grid view when Back button is clicked', async () => {
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    fireEvent.click(await screen.findByTestId('pipeline-card-news_blog'))
    await waitFor(() => {
      expect(screen.getByText('Stages (5)')).toBeInTheDocument()
    })
    fireEvent.click(screen.getByText('← Back'))
    expect(screen.getByText('changelog')).toBeInTheDocument()
    expect(screen.queryByText('Stages (5)')).not.toBeInTheDocument()
  })

  it('shows honest message when pipeline has no runs', async () => {
    mockListRuns.mockResolvedValue([])
    render(<PipelineDetailArea pipelines={mockPipelines} onUpdate={vi.fn()} onViewMemory={vi.fn()} onEdit={vi.fn()} />)
    fireEvent.click(await screen.findByTestId('pipeline-card-news_blog'))
    await waitFor(() => {
      expect(screen.getByText('No runs recorded yet.')).toBeInTheDocument()
    })
  })
})

import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import PipelineEditor from './PipelineEditor'
import type { Pipeline } from '../types/pipeline'

const { mockCreate, mockUpdate, mockTemplates } = vi.hoisted(() => ({
  mockCreate: vi.fn(),
  mockUpdate: vi.fn(),
  mockTemplates: vi.fn(),
}))

vi.mock('../hooks/useAPI', () => ({
  useAPI: () => ({
    createPipeline: mockCreate,
    updatePipeline: mockUpdate,
    listTemplates: mockTemplates,
  }),
}))

/** The server really sends these actions (news_blog.yaml uses web_fetch and
    git_publish), so the fixture is factual regardless of how narrow the TS
    union is. One cast at the boundary, mirroring App.tsx's `detail as Pipeline`. */
function pipelineWith(action: string): Pipeline {
  return {
    name: 'news_blog',
    description: 'real pipeline',
    schedule: { enabled: false, cron: '' },
    model: { preferred: 'google/gemma-4-31b-it:free', fallbacks: [], max_tokens: 2048, temperature: 0.4 },
    stages: [{ id: 'publish', action, output_key: 'published' }],
    limits: { require_review: true, max_cost_per_run_usd: 0, max_retries_per_stage: 3, dead_loop_failures: 3 },
    cache: { enabled: true, ttl_minutes: 60 },
  } as unknown as Pipeline
}

async function openStages() {
  fireEvent.click(await screen.findByRole('button', { name: /Stages \(1\)/ }))
}

describe('PipelineEditor — action parity (21f-p1, closes P2)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockTemplates.mockResolvedValue([])
    mockCreate.mockResolvedValue({})
    mockUpdate.mockResolvedValue({})
  })

  it('represents a git_publish stage instead of silently showing another action', async () => {
    render(<PipelineEditor pipeline={pipelineWith('git_publish')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    // The select must DISPLAY the real action. Before parity it fell back to
    // the first option, misreporting the config (G5.1) and losing it on touch.
    expect(await screen.findByDisplayValue('git_publish')).toBeInTheDocument()
  })

  it('represents a web_fetch stage', async () => {
    render(<PipelineEditor pipeline={pipelineWith('web_fetch')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByDisplayValue('web_fetch')).toBeInTheDocument()
  })

  it('keeps the real action after editing an unrelated stage field', async () => {
    render(<PipelineEditor pipeline={pipelineWith('git_publish')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    const idInput = await screen.findByDisplayValue('publish')
    fireEvent.change(idInput, { target: { value: 'publish_pr' } })
    expect(screen.getByDisplayValue('git_publish')).toBeInTheDocument()
  })

  it('lets the user pick any of the five supported actions', async () => {
    render(<PipelineEditor pipeline={pipelineWith('generate')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByRole('option', { name: 'git_publish' })).not.toBeDisabled()
    expect(screen.getByRole('option', { name: 'web_fetch' })).not.toBeDisabled()
    expect(screen.getByRole('option', { name: 'generate' })).not.toBeDisabled()
    expect(screen.getByRole('option', { name: 'self_review' })).not.toBeDisabled()
    expect(screen.getByRole('option', { name: 'http_post' })).not.toBeDisabled()
  })

  it('defaults a new pipeline to a real model ID, not a fictional one', async () => {
    render(<PipelineEditor onClose={vi.fn()} onSaved={vi.fn()} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Model' }))
    const preferred = await screen.findByLabelText('Preferred model')
    expect(preferred).toHaveValue('google/gemma-4-31b-it:free')
    expect((preferred as HTMLInputElement).value).not.toContain('omniroute/')
  })

  it('still saves an untouched git_publish pipeline without dropping the action', async () => {
    render(<PipelineEditor pipeline={pipelineWith('git_publish')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    fireEvent.click(screen.getByRole('button', { name: 'Update pipeline' }))
    await waitFor(() => expect(mockUpdate).toHaveBeenCalled())
    const [, sent] = mockUpdate.mock.calls[0]
    expect(sent.stages[0].action).toBe('git_publish')
  })
})


describe('PipelineEditor — per-action config fields (21f-p2, closes P2)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockTemplates.mockResolvedValue([])
    mockCreate.mockResolvedValue({})
    mockUpdate.mockResolvedValue({})
  })

  function pipelineWithConfig(action: string, config: Record<string, unknown>): Pipeline {
    return {
      name: 'test_pipeline',
      description: 'config test',
      schedule: { enabled: false, cron: '' },
      model: { preferred: 'google/gemma-4-31b-it:free', fallbacks: [], max_tokens: 2048, temperature: 0.4 },
      stages: [{ id: 'fetch', action, output_key: 'out', config }],
      limits: { require_review: true, max_cost_per_run_usd: 0, max_retries_per_stage: 3, dead_loop_failures: 3 },
      cache: { enabled: true, ttl_minutes: 60 },
    } as unknown as Pipeline
  }

  it('renders web_fetch config fields when action is web_fetch', async () => {
    render(<PipelineEditor pipeline={pipelineWithConfig('web_fetch', { urls: ['https://example.com/rss'], max_items: 6 })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByLabelText('RSS Feed URLs (one per line)')).toBeInTheDocument()
    expect(screen.getByLabelText('Max items')).toHaveValue(6)
    expect(screen.getByLabelText('Max age (hours)')).toHaveValue(24)
  })

  it('renders git_publish config fields when action is git_publish', async () => {
    render(<PipelineEditor pipeline={pipelineWithConfig('git_publish', { repo: 'owner/repo', base_branch: 'main', pat_env: 'MY_PAT' })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByLabelText('Repository (owner/name)')).toHaveValue('owner/repo')
    expect(screen.getByLabelText('Base branch')).toHaveValue('main')
    expect(screen.getByLabelText('PAT env var name')).toHaveValue('MY_PAT')
  })

  it('preserves web_fetch config on round-trip save', async () => {
    const urls = ['https://a.com/rss', 'https://b.com/rss']
    render(<PipelineEditor pipeline={pipelineWithConfig('web_fetch', { urls, max_items: 8, max_age_hours: 48 })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    fireEvent.click(screen.getByRole('button', { name: 'Update pipeline' }))
    await waitFor(() => expect(mockUpdate).toHaveBeenCalled())
    const [, sent] = mockUpdate.mock.calls[0]
    expect(sent.stages[0].config.urls).toEqual(urls)
    expect(sent.stages[0].config.max_items).toBe(8)
    expect(sent.stages[0].config.max_age_hours).toBe(48)
  })

  it('preserves git_publish config on round-trip save', async () => {
    render(<PipelineEditor pipeline={pipelineWithConfig('git_publish', { repo: 'my/repo', branch_prefix: 'draft/', labels: ['ai', 'test'], pat_env: 'GH_TOKEN' })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    fireEvent.click(screen.getByRole('button', { name: 'Update pipeline' }))
    await waitFor(() => expect(mockUpdate).toHaveBeenCalled())
    const [, sent] = mockUpdate.mock.calls[0]
    expect(sent.stages[0].config.repo).toBe('my/repo')
    expect(sent.stages[0].config.branch_prefix).toBe('draft/')
    expect(sent.stages[0].config.labels).toEqual(['ai', 'test'])
    expect(sent.stages[0].config.pat_env).toBe('GH_TOKEN')
  })

  it('renders pat_env as the env var name only, never a token value', async () => {
    render(<PipelineEditor pipeline={pipelineWithConfig('git_publish', { pat_env: 'AILOOP_GITHUB_PAT' })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    const patInput = await screen.findByLabelText('PAT env var name')
    expect(patInput).toHaveValue('AILOOP_GITHUB_PAT')
    // The input must NOT contain any token-like value (G2.1/G2.6)
    expect((patInput as HTMLInputElement).value).not.toMatch(/^(ghp_|sk-|Bearer)/)
  })

  it('renders generate output_contract fields', async () => {
    render(<PipelineEditor pipeline={pipelineWithConfig('generate', { output_contract: { min_words: 600, max_words: 900, tldr_bullets: 3 } })} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByLabelText('Min words')).toHaveValue(600)
    expect(screen.getByLabelText('Max words')).toHaveValue(900)
    expect(screen.getByLabelText('TL;DR bullets')).toHaveValue(3)
  })
})

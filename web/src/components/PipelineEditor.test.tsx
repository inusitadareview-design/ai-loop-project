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

  it('does not let the user PICK an action whose config fields do not exist yet', async () => {
    render(<PipelineEditor pipeline={pipelineWith('generate')} onClose={vi.fn()} onSaved={vi.fn()} />)
    await openStages()
    expect(await screen.findByRole('option', { name: 'git_publish' })).toBeDisabled()
    expect(screen.getByRole('option', { name: 'web_fetch' })).toBeDisabled()
    expect(screen.getByRole('option', { name: 'generate' })).not.toBeDisabled()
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

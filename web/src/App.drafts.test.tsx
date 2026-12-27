import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import App from './App'
import type { Draft } from './components/DraftReview'

const fetchMock = vi.fn()

function json(body: unknown): Response {
  return { ok: true, status: 200, json: async () => body } as unknown as Response
}

// Same shape as App.settings.test: the fallback THROWS and names the endpoint,
// so an unmocked fetch can never masquerade as a missing affordance.
const ENDPOINTS: Record<string, unknown> = {
  '/version': { version: 'test' },
  '/api/v1/pipelines': [],
  '/api/v1/secrets': { names: [] },
  '/api/v1/budget': { daily_limit_usd: 10, spent_usd: 0, remaining_usd: 10 },
  '/api/v1/schedule/status': { timezone: 'UTC', pipelines: [] },
  '/api/v1/settings': { settings: {} },
}

function mkDraft(pipeline: string, ts: string, extra: Partial<Draft> = {}): Draft {
  return {
    id: `${pipeline}-${ts}`,
    pipeline,
    created_at: '2026-12-10T10:00:00Z',
    stage_id: 'publish',
    inputs: {},
    all_outputs: { post: `${pipeline.toUpperCase()} CONTENT` },
    filename: `${pipeline}.${ts}.draft.json`,
    ...extra,
  }
}

let drafts: Draft[] = []

describe('App — drafts route is a real area', () => {
  beforeEach(() => {
    drafts = [
      mkDraft('alpha', '1794166489962482185', {
        review_criteria: ['factual_sources_cited'],
        review_reasoning: 'ALPHA REASONING',
      }),
      { ...mkDraft('beta', '1794246566550647710'), created_at: '2026-12-09T10:00:00Z' },
    ]
    fetchMock.mockReset()
    fetchMock.mockImplementation(async (url: string, opts?: RequestInit) => {
      const method = opts?.method ?? 'GET'
      const m = /^\/api\/v1\/drafts\/([^/]+)\/(approve|reject)$/.exec(url)
      if (method === 'POST' && m) {
        const id = decodeURIComponent(m[1])
        drafts = drafts.filter((d) => d.id !== id)
        return json({ status: 'approved', draft_id: id, pipeline: 'x' })
      }
      if (url === '/api/v1/drafts') return json(drafts)
      if (url in ENDPOINTS) return json(ENDPOINTS[url])
      throw new Error('unmocked endpoint: ' + url)
    })
    vi.stubGlobal('fetch', fetchMock)
    window.location.hash = '#/drafts'
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    window.location.hash = ''
  })

  it('offers filter and sort controls the dashboard list does not have', async () => {
    render(<App />)
    expect(await screen.findByLabelText('Filter by pipeline')).toBeInTheDocument()
    expect(screen.getByLabelText('Sort by')).toBeInTheDocument()
  })

  it('previews the selected output inline, with no modal dialog', async () => {
    render(<App />)
    expect(await screen.findByText('ALPHA CONTENT')).toBeInTheDocument()
    // Control, not a kill: DraftReview is mounted with draft=null today too.
    expect(screen.queryByRole('dialog')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Open draft beta' }))
    expect(await screen.findByText('BETA CONTENT')).toBeInTheDocument()
  })

  it('narrows the queue by pipeline', async () => {
    render(<App />)
    const filter = await screen.findByLabelText('Filter by pipeline')
    fireEvent.change(filter, { target: { value: 'beta' } })
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Open draft alpha' })).toBeNull()
    })
    expect(screen.getByRole('button', { name: 'Open draft beta' })).toBeInTheDocument()
  })

  it('approves the NAMED draft and leaves the other in the queue', async () => {
    render(<App />)
    await screen.findByText('ALPHA CONTENT')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Open draft alpha' })).toBeNull()
    })
    expect(screen.getByRole('button', { name: 'Open draft beta' })).toBeInTheDocument()
    const post = fetchMock.mock.calls.find(
      (c) => (c[1] as RequestInit | undefined)?.method === 'POST',
    )
    expect(post?.[0]).toBe('/api/v1/drafts/alpha-1794166489962482185/approve')
  })

  it('refuses a reject with an empty reason and issues no POST', async () => {
    render(<App />)
    await screen.findByText('ALPHA CONTENT')
    fireEvent.click(screen.getByRole('button', { name: 'Reject' }))
    expect(await screen.findByText('Please provide a reason for rejection')).toBeInTheDocument()
    expect(
      fetchMock.mock.calls.filter((c) => (c[1] as RequestInit | undefined)?.method === 'POST'),
    ).toHaveLength(0)
  })
  it('reports a non-array payload instead of crashing', async () => {
    fetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/v1/drafts') return json({ not: 'an array' })
      if (url in ENDPOINTS) return json(ENDPOINTS[url])
      throw new Error('unmocked endpoint: ' + url)
    })
    render(<App />)
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Draft list payload is not an array')
  })

  it('labels an unparseable date honestly, never NaN', async () => {
    drafts = [{ ...mkDraft('alpha', '1794166489962482185'), created_at: 'not-a-date' }]
    render(<App />)
    await screen.findByText('ALPHA CONTENT')
    expect(screen.getAllByText('unknown date').length).toBeGreaterThan(0)
    expect(screen.queryByText(/NaN/)).toBeNull()
  })

  it('reorders the queue when the sort changes', async () => {
    render(<App />)
    await screen.findByText('ALPHA CONTENT')
    fireEvent.change(screen.getByLabelText('Sort by'), { target: { value: 'oldest' } })
    expect(await screen.findByText('BETA CONTENT')).toBeInTheDocument()
    const first = screen.getAllByRole('button', { name: /^Open draft/ })[0]
    expect(first.textContent).toContain('beta')
  })

  it('previews the output key the operator picks, not the last key', async () => {
    drafts = [{
      ...mkDraft('alpha', '1794166489962482185'),
      all_outputs: { aaa: 'FIRST KEY CONTENT', zzz: 'LAST KEY CONTENT' },
    }]
    render(<App />)
    expect(await screen.findByText('FIRST KEY CONTENT')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Output'), { target: { value: 'zzz' } })
    expect(await screen.findByText('LAST KEY CONTENT')).toBeInTheDocument()
  })
  it('says the filter matched nothing, not that there are no drafts', async () => {
    render(<App />)
    await screen.findByText('ALPHA CONTENT')
    fireEvent.change(screen.getByLabelText('Filter by pipeline'), { target: { value: 'zzz-no-such-pipeline' } })
    expect(await screen.findByText('No drafts match this filter')).toBeInTheDocument()
    expect(screen.queryByText('No drafts pending review')).toBeNull()
  })
})

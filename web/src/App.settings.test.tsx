import { render, screen } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import App from './App'

const fetchMock = vi.fn()

function json(body: unknown): Response {
  return { ok: true, status: 200, json: async () => body } as unknown as Response
}

// Every endpoint App and its mounted children touch on the two routes under test.
// The fallback THROWS: an unmocked endpoint must name itself, never feed a
// component a shape that silently crashes the whole tree.
const ENDPOINTS: Record<string, unknown> = {
  '/version': { version: 'test' },
  '/api/v1/pipelines': [],
  '/api/v1/secrets': { names: [] },
  '/api/v1/drafts': [],
  '/api/v1/budget': { daily_limit_usd: 10, spent_usd: 0, remaining_usd: 10 },
  '/api/v1/schedule/status': { timezone: 'UTC', pipelines: [] },
}

describe('App — settings route reaches the secrets panel', () => {
  beforeEach(() => {
    fetchMock.mockReset()
    fetchMock.mockImplementation(async (url: string) => {
      if (url in ENDPOINTS) return json(ENDPOINTS[url])
      throw new Error('unmocked endpoint: ' + url)
    })
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    window.location.hash = ''
  })

  it('renders the secrets panel on the settings route', async () => {
    window.location.hash = '#/settings'
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Secrets' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Settings' })).toBeInTheDocument()
  })

  it('does not render the secrets panel on the dashboard route', async () => {
    window.location.hash = '#/dashboard'
    render(<App />)
    await screen.findByText(/No pipelines yet/)
    expect(screen.queryByRole('heading', { name: 'Secrets' })).not.toBeInTheDocument()
  })
})

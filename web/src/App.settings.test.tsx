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
  // Recorded from the live curl GET /api/v1/settings (v1.134.0 handoff RAW).
  '/api/v1/settings': { settings: {
    'budget.daily_limit_usd': 0,
    'budget.max_requests_per_minute': 20,
    'budget.cost_per_1k_input_tokens': 0,
    'budget.cost_per_1k_output_tokens': 0,
    'budget.backoff_base_seconds': 2,
    'scheduler.enabled': false,
    'pipeline.require_review': true,
    'logging.level': 'info',
  } },
}

describe('App — settings route reaches both settings panels', () => {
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

  it('mounts SettingsPanel above SecretsPanel on the settings route', async () => {
    window.location.hash = '#/settings'
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Secrets' })).toBeInTheDocument()

    // The shell renders ROUTE_TITLES[route] as an h2 (App.tsx:224), so a heading
    // named 'Settings' exists even with the panel UNMOUNTED — measured NO-KILL.
    // Only SettingsPanel renders a field label and the Save button.
    const field = await screen.findByLabelText('budget.daily_limit_usd')
    expect(field).toBeInTheDocument()
    const save = screen.getByRole('button', { name: 'Save Settings' })

    // contract: SettingsPanel ABOVE SecretsPanel in document order.
    const secrets = screen.getByRole('heading', { name: 'Secrets' })
    expect(save.compareDocumentPosition(secrets) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('does not render the secrets panel on the dashboard route', async () => {
    window.location.hash = '#/dashboard'
    render(<App />)
    await screen.findByText(/No pipelines yet/)
    expect(screen.queryByRole('heading', { name: 'Secrets' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('budget.daily_limit_usd')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save Settings' })).not.toBeInTheDocument()
  })
})

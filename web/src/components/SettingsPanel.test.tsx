import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import SettingsPanel from './SettingsPanel'

const fetchMock = vi.fn()

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status >= 200 && status < 300, status, json: async () => body } as unknown as Response
}

const SETTINGS_OK = {
  settings: {
    'budget.daily_limit_usd': 10.0,
    'budget.max_requests_per_minute': 20,
    'budget.cost_per_1k_input_tokens': 0.002,
    'budget.cost_per_1k_output_tokens': 0.002,
    'budget.backoff_base_seconds': 2,
    'scheduler.enabled': true,
    'pipeline.require_review': true,
    'logging.level': 'info',
  }
}

describe('SettingsPanel — settings editor', () => {
  beforeEach(() => {
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => { vi.unstubAllGlobals() })

  it('calls GET /api/v1/settings on mount and renders the 8 fields', async () => {
    fetchMock.mockImplementation(async (url: string, options?: RequestInit) => {
      if (options?.method === 'PUT') return jsonResponse(200, { changed: [], restart_required: false, path: '' })
      return jsonResponse(200, SETTINGS_OK)
    })

    render(<SettingsPanel />)

    await waitFor(() => {
      expect(screen.getByText('Settings')).toBeDefined()
    })

    // Verify GET was called
    const getCalls = fetchMock.mock.calls.filter(([url]) => url === '/api/v1/settings' && !fetchMock.mock.calls.find(([, o]) => o?.method === 'PUT'))
    expect(getCalls.length).toBeGreaterThan(0)

    // Verify fields are rendered
    expect(screen.getByLabelText('budget.daily_limit_usd')).toBeDefined()
    expect(screen.getByLabelText('budget.max_requests_per_minute')).toBeDefined()
    expect(screen.getByLabelText('scheduler.enabled')).toBeDefined()
    expect(screen.getByLabelText('logging.level')).toBeDefined()
  })

  it('shows error state when GET fails', async () => {
    fetchMock.mockImplementation(async () => jsonResponse(500, { error: 'internal error' }))

    render(<SettingsPanel />)

    await waitFor(() => {
      expect(screen.getByText(/Could not load settings/)).toBeDefined()
    })
  })

  it('sends PUT with all fields when Save is clicked', async () => {
    fetchMock.mockImplementation(async (url: string, options?: RequestInit) => {
      if (options?.method === 'PUT') {
        return jsonResponse(200, { changed: ['budget.daily_limit_usd'], restart_required: true, path: 'data/settings.yaml' })
      }
      return jsonResponse(200, SETTINGS_OK)
    })

    render(<SettingsPanel />)

    await waitFor(() => {
      expect(screen.getByText('Save Settings')).toBeDefined()
    })

    // Change a value
    const input = screen.getByLabelText('budget.daily_limit_usd') as HTMLInputElement
    fireEvent.change(input, { target: { value: '15.0' } })

    // Click save
    screen.getByText('Save Settings').click()

    await waitFor(() => {
      const putCalls = fetchMock.mock.calls.filter(([, o]) => o?.method === 'PUT')
      expect(putCalls.length).toBeGreaterThan(0)
      const body = JSON.parse((putCalls[0][1] as RequestInit).body as string)
      expect(body.settings['budget.daily_limit_usd']).toBe(15)
    })
  })

  it('renders the restart banner from the PUT response (count + path), not local state', async () => {
    fetchMock.mockImplementation(async (url: string, options?: RequestInit) => {
      if (url === '/api/v1/settings' && options?.method === 'PUT') {
        return jsonResponse(200, { changed: ['logging.level'], restart_required: true, path: 'data/settings.yaml' })
      }
      if (url === '/api/v1/settings') return jsonResponse(200, SETTINGS_OK)
      throw new Error(`unmocked endpoint: ${url}`)
    })

    render(<SettingsPanel />)
    await screen.findByText('Settings')

    // One field edited; the server answers changed:[one]. values still holds 8 keys,
    // so an implementation counting local state would say 8 and fail this assertion.
    fireEvent.change(screen.getByLabelText('logging.level'), { target: { value: 'debug' } })
    fireEvent.click(screen.getByText('Save Settings'))

    const banner = await screen.findByText(/field\(s\) updated in/)
    expect(banner.textContent).toBe('1 field(s) updated in data/settings.yaml. Restart the backend to apply.')
  })
})

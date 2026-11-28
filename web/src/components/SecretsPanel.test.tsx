import { render, screen, fireEvent } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import SecretsPanel from './SecretsPanel'

const fetchMock = vi.fn()

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status >= 200 && status < 300, status, json: async () => body } as unknown as Response
}

const PUT_OK = { status: 'ok', names: ['GITHUB_PAT', 'OPENAI_API_KEY'], restart_required: true }
const BAD_NAME = 'api: save secrets: config: invalid secret name "bad-name" (want UPPER_SNAKE_CASE)'
const PROBE_VALUE = 'probe-value-123'

function routeFetch(put: { status: number; body: unknown }) {
  fetchMock.mockImplementation(async (_url: string, options?: RequestInit) =>
    options?.method === 'PUT'
      ? jsonResponse(put.status, put.body)
      : jsonResponse(200, { names: ['GITHUB_PAT'] })
  )
}

function fill(name: string, value: string) {
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: name } })
  fireEvent.change(screen.getByLabelText('Value'), { target: { value } })
  fireEvent.click(screen.getByRole('button', { name: 'Save secret' }))
}

describe('SecretsPanel — write-only secrets writer', () => {
  beforeEach(() => {
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => { vi.unstubAllGlobals() })

  it('sends the secrets envelope, clears the value and declares the restart', async () => {
    routeFetch({ status: 200, body: PUT_OK })
    render(<SecretsPanel />)
    await screen.findByText('GITHUB_PAT')

    fill('OPENAI_API_KEY', PROBE_VALUE)
    await screen.findByRole('status')

    const put = fetchMock.mock.calls.find(([, o]) => (o as RequestInit)?.method === 'PUT')
    expect(put?.[0]).toBe('/api/v1/secrets')
    expect(JSON.parse((put![1] as RequestInit).body as string))
      .toEqual({ secrets: { OPENAI_API_KEY: PROBE_VALUE } })

    expect((screen.getByLabelText('Value') as HTMLInputElement).value).toBe('')
    expect(document.body.textContent).not.toContain(PROBE_VALUE)
    expect(screen.getByText('OPENAI_API_KEY')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent(/Restart the backend/)
  })

  it('surfaces the server rejection without echoing the value or faking success', async () => {
    routeFetch({ status: 400, body: { error: BAD_NAME } })
    render(<SecretsPanel />)
    await screen.findByText('GITHUB_PAT')

    fill('bad-name', PROBE_VALUE)

    expect(await screen.findByRole('alert')).toHaveTextContent(BAD_NAME)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByText('bad-name')).not.toBeInTheDocument()
    expect(document.body.textContent).not.toContain(PROBE_VALUE)
  })

  it('reports an unreadable list instead of rendering an empty one', async () => {
    fetchMock.mockImplementation(async () =>
      jsonResponse(500, { error: 'api: read secret names: permission denied' }))
    render(<SecretsPanel />)

    expect(await screen.findByRole('alert')).toHaveTextContent('permission denied')
    expect(screen.queryByText('No secrets stored yet')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })
})

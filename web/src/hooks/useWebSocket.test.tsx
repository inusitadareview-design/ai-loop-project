import { render, screen, waitFor, act } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import React from 'react'
import { useWebSocket, type WSEvent } from './useWebSocket'

const WS_URL = 'ws://127.0.0.1:8080/api/v1/ws'

// WebSocket is a PROCESS BOUNDARY (network), so a fake is allowed by G5.6.
// TWO contract points a real browser honours and my first fake did NOT:
//   1. close() during CONNECTING goes to CLOSED and NEVER fires onopen.
//   2. a closed socket never returns to OPEN.
class FakeWS {
  static instances: FakeWS[] = []
  readyState = 0
  private disposed = false
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: string }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  constructor(public url: string) {
    FakeWS.instances.push(this)
    queueMicrotask(() => {
      if (this.disposed) return
      this.readyState = 1
      this.onopen?.()
    })
  }
  close() {
    if (this.disposed) return
    this.disposed = true
    this.readyState = 3
    queueMicrotask(() => { this.onclose?.() })
  }
  send(_data: string) {}
  static live() { return FakeWS.instances.filter((s) => !s.disposed) }
}

// STABLE identity, mirroring App.tsx's useCallback contract. An inline arrow
// would change connect() on every render and manufacture reconnect churn.
const seen: string[] = []
const onMsg = (e: WSEvent) => { seen.push(e.type) }

function Probe() {
  const { status } = useWebSocket({ url: WS_URL, reconnectDelayMs: 10 })
  return <span data-testid="status">{status}</span>
}
function Counting() {
  useWebSocket({ url: WS_URL, reconnectDelayMs: 10, onMessage: onMsg })
  return null
}

// Wait on a STABLE observable: the instance count ceasing to grow. A waitFor
// whose predicate IS the assertion resolves on its FIRST check, which can
// precede the 10ms reconnect and pass without ever seeing the settled state.
async function settled() {
  let prev = -1
  for (let i = 0; i < 60; i++) {
    // Flush inside act: the socket callbacks and the reconnect timer resolve
    // during this wait, and a bare sleep lets them land outside act.
    await act(async () => { await new Promise((r) => setTimeout(r, 10)) })
    if (FakeWS.instances.length === prev) return
    prev = FakeWS.instances.length
  }
  throw new Error('socket count never stabilised')
}

describe('useWebSocket — one live connection', () => {
  beforeEach(() => {
    FakeWS.instances = []
    seen.length = 0
    vi.stubGlobal('WebSocket', FakeWS)
  })
  afterEach(() => { vi.unstubAllGlobals() })

  it('keeps exactly ONE socket open under StrictMode', async () => {
    render(<React.StrictMode><Probe /></React.StrictMode>)
    await waitFor(() => expect(screen.getByTestId('status').textContent).toBe('open'))
    await settled()
    expect(FakeWS.live().length).toBe(1)
  })

  it('dispatches ONE onMessage per broadcast, not one per socket', async () => {
    render(<React.StrictMode><Counting /></React.StrictMode>)
    await waitFor(() => expect(FakeWS.live().length).toBeGreaterThan(0))
    await settled()
    const frame = JSON.stringify({
      type: 'draft_rejected',
      timestamp: '2026-12-11T17:42:34-03:00',
      payload: { pipeline: 'news_blog' },
    })
    const live = FakeWS.live()
    await act(async () => { for (const s of live) s.onmessage?.({ data: frame }) })
    expect(live.length).toBe(1)
    expect(seen).toEqual(['draft_rejected'])
  })
  it('still reconnects when the CURRENT socket drops', async () => {
    render(<React.StrictMode><Probe /></React.StrictMode>)
    await waitFor(() => expect(screen.getByTestId('status').textContent).toBe('open'))
    await settled()
    expect(FakeWS.live().length).toBe(1)
    const before = FakeWS.instances.length
    FakeWS.live()[0].close()
    await waitFor(() => expect(FakeWS.instances.length).toBeGreaterThan(before))
    await settled()
    expect(FakeWS.live().length).toBe(1)
  })
})

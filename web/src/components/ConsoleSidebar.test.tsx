import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { describe, it, expect, afterEach } from 'vitest'
import { ConsoleSidebar, ROUTE_TITLES } from './ConsoleSidebar'
import { ROUTES, useHashRoute } from '../hooks/useHashRoute'

function Harness() {
  const { route, navigate } = useHashRoute()
  return (
    <ConsoleSidebar
      route={route}
      onNavigate={navigate}
      open={false}
      onClose={() => {}}
      version="test"
      connected
    />
  )
}

describe('ConsoleSidebar — route wiring', () => {
  afterEach(() => { window.location.hash = '' })

  it('renders one nav entry per declared route', () => {
    render(<Harness />)
    // A route added to the union but not to NAV must fail here.
    expect(screen.getAllByRole('button')).toHaveLength(ROUTES.length)
    expect(Object.keys(ROUTE_TITLES).sort()).toEqual([...ROUTES].sort())
  })

  it('reaches the settings hash through the real router', async () => {
    window.location.hash = '#/dashboard'
    render(<Harness />)
    fireEvent.click(screen.getByRole('button', { name: /Settings/ }))
    await waitFor(() => expect(window.location.hash).toBe('#/settings'))
  })

  it('resolves the settings hash to an active nav item', async () => {
    window.location.hash = '#/settings'
    render(<Harness />)
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /Settings/ })).toHaveAttribute('aria-current', 'page')
    )
  })

  it('falls back to dashboard on an unknown hash instead of a dead route', async () => {
    window.location.hash = '#/does-not-exist'
    render(<Harness />)
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /Dashboard/ })).toHaveAttribute('aria-current', 'page')
    )
    expect(screen.getByRole('button', { name: /Settings/ })).not.toHaveAttribute('aria-current')
  })

  it('activates exactly one nav entry for every declared route', () => {
    render(<Harness />)
    const nav = screen.getByRole('navigation')
    const activeByRoute: Record<string, number> = {}
    for (const r of ROUTES) {
      window.location.hash = `#/${r}`
      fireEvent(window, new Event('hashchange'))
      activeByRoute[r] = within(nav).getAllByRole('button')
        .filter((b) => b.getAttribute('aria-current') === 'page').length
    }
    // Cardinality alone lets a duplicated route hide an omitted one.
    expect(activeByRoute).toEqual(Object.fromEntries(ROUTES.map((r) => [r, 1])))
  })
})

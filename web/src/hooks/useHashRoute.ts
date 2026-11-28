import { useCallback, useEffect, useState } from 'react'

/**
 * Hash-based routing with zero dependencies.
 * A router library would add npm surface for no benefit here (CVE history
 * v1.8.2), and the console has a handful of flat routes.
 */
export type Route = 'dashboard' | 'pipelines' | 'runs' | 'drafts' | 'schedule' | 'budget' | 'settings'

export const ROUTES: readonly Route[] = [
  'dashboard',
  'pipelines',
  'runs',
  'drafts',
  'schedule',
  'budget',
  'settings',
] as const

const FALLBACK: Route = 'dashboard'

function parseHash(): Route {
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0]
  return (ROUTES as readonly string[]).includes(raw) ? (raw as Route) : FALLBACK
}

export function useHashRoute() {
  const [route, setRoute] = useState<Route>(() => parseHash())

  useEffect(() => {
    const onHashChange = () => setRoute(parseHash())
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  const navigate = useCallback((next: Route) => {
    window.location.hash = `#/${next}`
  }, [])

  return { route, navigate }
}
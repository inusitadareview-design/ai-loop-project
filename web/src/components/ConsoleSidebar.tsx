import type { Route } from '../hooks/useHashRoute'

interface NavItem {
  route: Route
  label: string
  hint: string
  icon: JSX.Element
}

const iconProps = {
  width: 20,
  height: 20,
  viewBox: '0 0 24 24',
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: 1.7,
  strokeLinecap: 'round' as const,
  strokeLinejoin: 'round' as const,
  'aria-hidden': true,
}

const NAV: NavItem[] = [
  {
    route: 'dashboard',
    label: 'Dashboard',
    hint: 'Overview',
    icon: (
      <svg {...iconProps}>
        <rect x="3" y="3" width="7" height="9" rx="1.5" />
        <rect x="14" y="3" width="7" height="5" rx="1.5" />
        <rect x="14" y="12" width="7" height="9" rx="1.5" />
        <rect x="3" y="16" width="7" height="5" rx="1.5" />
      </svg>
    ),
  },
  {
    route: 'pipelines',
    label: 'Pipelines',
    hint: 'Definitions and runs',
    icon: (
      <svg {...iconProps}>
        <circle cx="5" cy="6" r="2.5" />
        <circle cx="19" cy="12" r="2.5" />
        <circle cx="5" cy="18" r="2.5" />
        <path d="M7.5 6h5a4 4 0 0 1 4 4v0M7.5 18h5a4 4 0 0 0 4-4v0" />
      </svg>
    ),
  },
  {
    route: 'runs',
    label: 'Runs',
    hint: 'Executions and logs',
    icon: (
      <svg {...iconProps}>
        <rect x="3" y="4" width="18" height="16" rx="2" />
        <path d="M7 9l3 3-3 3M13 15h4" />
      </svg>
    ),
  },
  {
    route: 'drafts',
    label: 'Drafts',
    hint: 'Human approval',
    icon: (
      <svg {...iconProps}>
        <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
        <path d="M14 3v5h5" />
        <path d="M9 14l2 2 4-4" />
      </svg>
    ),
  },
  {
    route: 'schedule',
    label: 'Schedule',
    hint: 'Cron triggers',
    icon: (
      <svg {...iconProps}>
        <rect x="3" y="5" width="18" height="16" rx="2" />
        <path d="M8 3v4M16 3v4M3 10h18" />
      </svg>
    ),
  },
  {
    route: 'budget',
    label: 'Budget',
    hint: 'Daily spend',
    icon: (
      <svg {...iconProps}>
        <rect x="3" y="6" width="18" height="13" rx="2.5" />
        <path d="M3 10h18" />
        <circle cx="17" cy="14.5" r="1.4" />
      </svg>
    ),
  },
  {
    route: 'settings',
    label: 'Settings',
    hint: 'Secrets',
    icon: (
      <svg {...iconProps}>
        <rect x="4" y="10" width="16" height="10" rx="2" />
        <path d="M8 10V7a4 4 0 0 1 8 0v3" />
        <circle cx="12" cy="15" r="1.4" />
      </svg>
    ),
  },
]

interface ConsoleSidebarProps {
  route: Route
  onNavigate: (next: Route) => void
  open: boolean
  onClose: () => void
  version: string
  connected: boolean
}

export function ConsoleSidebar({
  route,
  onNavigate,
  open,
  onClose,
  version,
  connected,
}: ConsoleSidebarProps) {
  return (
    <>
      {/* Mobile scrim sits at 20, panel at 25 — below the theme toggle (30)
          and every overlay in the canonical z-index scale, so an open modal
          always covers the navigation. */}
      {open && <div className="console-scrim" onClick={onClose} aria-hidden="true" />}

      <aside
        className={`console-sidebar ${open ? 'console-sidebar--open' : ''}`}
        aria-label="Console navigation"
      >
        <div className="console-brand">
          <span className="console-brand-mark" aria-hidden="true">
            <svg width="22" height="22" viewBox="0 0 24 24" fill="none"
                 stroke="currentColor" strokeWidth="1.9" strokeLinecap="round">
              <path d="M4 12a8 8 0 0 1 13.7-5.6M20 12a8 8 0 0 1-13.7 5.6" />
              <path d="M17 3v4h-4M7 21v-4h4" />
            </svg>
          </span>
          <div>
            <h1 className="console-brand-name">AI Loop</h1>
            <p className="console-brand-sub">Autonomous AI Pipeline Orchestrator</p>
          </div>
        </div>

        <nav className="console-nav">
          {NAV.map((item) => {
            const active = item.route === route
            return (
              <button
                key={item.route}
                type="button"
                className={`console-nav-item ${active ? 'console-nav-item--active' : ''}`}
                aria-current={active ? 'page' : undefined}
                onClick={() => {
                  onNavigate(item.route)
                  onClose()
                }}
              >
                <span className="console-nav-icon">{item.icon}</span>
                <span className="console-nav-text">
                  <span className="console-nav-label">{item.label}</span>
                  <span className="console-nav-hint">{item.hint}</span>
                </span>
              </button>
            )
          })}
        </nav>

        <div className="console-sidebar-foot">
          <span className={`console-dot ${connected ? 'console-dot--live' : ''}`} aria-hidden="true" />
          <span className="console-foot-text">
            {connected ? 'Backend connected' : 'Backend offline'}
            {version && <span className="console-foot-version"> · v{version}</span>}
          </span>
        </div>
      </aside>
    </>
  )
}

export const ROUTE_TITLES: Record<Route, string> = {
  dashboard: 'Dashboard',
  pipelines: 'Pipelines',
    runs: 'Run inspector',
  drafts: 'Drafts pending review',
  schedule: 'Scheduled execution',
  budget: 'Daily budget',
  settings: 'Settings',
}
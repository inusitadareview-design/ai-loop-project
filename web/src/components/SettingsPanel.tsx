import { useCallback, useEffect, useState } from 'react'
import { useAPI } from '../hooks/useAPI'
import './SettingsPanel.css'

type Field = { key: string; label: string; unit?: string; step?: string }

const BUDGET_FIELDS: Field[] = [
  { key: 'budget.daily_limit_usd', label: 'Daily spending limit', unit: 'USD', step: '0.01' },
  { key: 'budget.max_requests_per_minute', label: 'Request rate limit', unit: 'req/min', step: '1' },
  { key: 'budget.cost_per_1k_input_tokens', label: 'Input token cost', unit: 'USD/1k', step: '0.000001' },
  { key: 'budget.cost_per_1k_output_tokens', label: 'Output token cost', unit: 'USD/1k', step: '0.000001' },
  { key: 'budget.backoff_base_seconds', label: 'Retry backoff base', unit: 's', step: '1' },
]

const TOGGLE_FIELDS: Field[] = [
  { key: 'scheduler.enabled', label: 'Scheduler enabled' },
  { key: 'pipeline.require_review', label: 'Require human review' },
]

const LEVELS = ['debug', 'info', 'warn', 'error']

/**
 * Settings editor for the 8 allowlisted fields (v1.134.0).
 * Reads current values via GET /api/v1/settings, writes via PUT /api/v1/settings.
 * Config is immutable at runtime, so a write needs a restart.
 */
export default function SettingsPanel() {
  const { getSettings, putSettings } = useAPI()

  const [values, setValues] = useState<Record<string, any>>({})
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'error'>('loading')
  const [loadError, setLoadError] = useState('')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const [changedKeys, setChangedKeys] = useState<string[]>([])
  const [restartRequired, setRestartRequired] = useState(false)
  const [writtenPath, setWrittenPath] = useState('')

  const load = useCallback(async () => {
    setLoadState('loading')
    setLoadError('')
    try {
      const res = await getSettings()
      setValues(res.settings ?? {})
      setLoadState('ready')
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err))
      setLoadState('error')
    }
  }, [getSettings])

  useEffect(() => { void load() }, [load])

  async function handleSubmit() {
    if (saving || Object.keys(values).length === 0) return
    setSaving(true)
    setSaveError('')
    try {
      const res = await putSettings(values)
      setChangedKeys(res.changed ?? [])
      setRestartRequired(res.restart_required === true)
      setWrittenPath(res.path ?? '')
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  function handleChange(key: string, value: any) {
    setValues(prev => ({ ...prev, [key]: value }))
  }

  if (loadState === 'loading') {
    return (
      <section className="settings-panel">
        <h2 className="settings-title">Settings</h2>
        <p className="settings-loading" role="status">Loading settings…</p>
      </section>
    )
  }

  if (loadState === 'error') {
    return (
      <section className="settings-panel">
        <h2 className="settings-title">Settings</h2>
        <p className="settings-error" role="alert">Could not load settings: {loadError}</p>
        <div>
          <button className="btn btn--secondary btn--small" onClick={() => void load()}>Retry</button>
        </div>
      </section>
    )
  }

  return (
    <section className="settings-panel">
      <header className="settings-header">
        <div className="settings-heading">
          <h2 className="settings-title">Settings</h2>
          <p className="settings-subtitle">Runtime configuration written to data/settings.yaml</p>
        </div>
        <span className="settings-badge">8 fields</span>
      </header>

      {saveError && <p className="settings-error" role="alert">{saveError}</p>}
      {restartRequired && (
        <p className="settings-restart" role="status">
          {changedKeys.length} field(s) updated in {writtenPath}. Restart the backend to apply.
        </p>
      )}

      <div className="settings-form">
        <fieldset className="settings-group">
          <legend className="settings-legend">Budget</legend>
          <div className="settings-grid">
            {BUDGET_FIELDS.map(f => (
              <div key={f.key} className="settings-field">
                <label className="settings-label" htmlFor={f.key}>{f.label}</label>
                <code className="settings-key">{f.key}</code>
                <div className="settings-control">
                  <input
                    id={f.key}
                    className="settings-input"
                    type="number"
                    step={f.step}
                    value={values[f.key] ?? ''}
                    onChange={e => handleChange(f.key, parseFloat(e.target.value) || 0)}
                  />
                  {f.unit && <span className="settings-unit">{f.unit}</span>}
                </div>
              </div>
            ))}
          </div>
        </fieldset>

        <fieldset className="settings-group">
          <legend className="settings-legend">Execution</legend>
          <div className="settings-grid">
            {TOGGLE_FIELDS.map(f => (
              <div key={f.key} className="settings-field">
                <label className="settings-label" htmlFor={f.key}>{f.label}</label>
                <code className="settings-key">{f.key}</code>
                <div className="settings-toggle">
                  <input
                    id={f.key}
                    type="checkbox"
                    role="switch"
                    checked={values[f.key] === true}
                    onChange={e => handleChange(f.key, e.target.checked)}
                  />
                  <span className="settings-toggle-state">{values[f.key] === true ? 'on' : 'off'}</span>
                </div>
              </div>
            ))}
          </div>
        </fieldset>

        <fieldset className="settings-group">
          <legend className="settings-legend">Logging</legend>
          <div className="settings-grid">
            <div className="settings-field">
              <label className="settings-label" htmlFor="logging.level">Log level</label>
              <code className="settings-key">logging.level</code>
              <select
                id="logging.level"
                className="settings-input"
                value={values['logging.level'] ?? 'info'}
                onChange={e => handleChange('logging.level', e.target.value)}
              >
                {LEVELS.map(l => <option key={l} value={l}>{l}</option>)}
              </select>
            </div>
          </div>
        </fieldset>
      </div>

      <footer className="settings-footer">
        <span className="settings-foot-note">Changes apply after a backend restart.</span>
        <button className="btn btn--primary" onClick={handleSubmit} disabled={saving}>
          {saving ? 'Saving…' : 'Save Settings'}
        </button>
      </footer>
    </section>
  )
}

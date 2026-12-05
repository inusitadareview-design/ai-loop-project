import { useCallback, useEffect, useState } from 'react'
import { useAPI } from '../hooks/useAPI'
import './SettingsPanel.css'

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
    return <div className="settings-panel">Loading settings…</div>
  }

  if (loadState === 'error') {
    return (
      <div className="settings-panel">
        <p className="settings-error">Could not load settings: {loadError}</p>
        <button onClick={() => void load()}>Retry</button>
      </div>
    )
  }

  const numericFields = [
    'budget.daily_limit_usd',
    'budget.max_requests_per_minute',
    'budget.cost_per_1k_input_tokens',
    'budget.cost_per_1k_output_tokens',
    'budget.backoff_base_seconds',
  ]
  const boolFields = ['scheduler.enabled', 'pipeline.require_review']
  const selectFields = ['logging.level']

  return (
    <div className="settings-panel">
      <h2>Settings</h2>
      <p className="settings-hint">
        These fields are stored in data/settings.yaml. Changes require a backend restart to apply.
      </p>

      {saveError && <p className="settings-error">{saveError}</p>}
      {restartRequired && (
        <p className="settings-restart">
          {changedKeys.length} field(s) updated in {writtenPath}. Restart the backend to apply.
        </p>
      )}

      <div className="settings-form">
        {numericFields.map(key => (
          <div key={key} className="settings-field">
            <label htmlFor={key}>{key}</label>
            <input
              id={key}
              type="number"
              step="any"
              value={values[key] ?? ''}
              onChange={e => handleChange(key, parseFloat(e.target.value) || 0)}
            />
          </div>
        ))}

        {boolFields.map(key => (
          <div key={key} className="settings-field">
            <label htmlFor={key}>{key}</label>
            <input
              id={key}
              type="checkbox"
              checked={values[key] === true}
              onChange={e => handleChange(key, e.target.checked)}
            />
          </div>
        ))}

        {selectFields.map(key => (
          <div key={key} className="settings-field">
            <label htmlFor={key}>{key}</label>
            <select
              id={key}
              value={values[key] ?? 'info'}
              onChange={e => handleChange(key, e.target.value)}
            >
              <option value="debug">debug</option>
              <option value="info">info</option>
              <option value="warn">warn</option>
              <option value="error">error</option>
            </select>
          </div>
        ))}

        <button className="btn btn--primary" onClick={handleSubmit} disabled={saving}>
          {saving ? 'Saving…' : 'Save Settings'}
        </button>
      </div>
    </div>
  )
}

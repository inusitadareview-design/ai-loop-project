import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { useAPI } from '../hooks/useAPI'
import './SecretsPanel.css'

/**
 * Write-only secrets surface (G2.1/G2.5/G2.8).
 * The API returns NAMES only. A value is sent once, never read back, never
 * rendered. Config is immutable at runtime, so a write needs a restart.
 */
export default function SecretsPanel() {
  const { getSecretNames, putSecrets } = useAPI()

  const [names, setNames] = useState<string[]>([])
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'error'>('loading')
  const [loadError, setLoadError] = useState('')

  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  const [savedName, setSavedName] = useState('')
  const [restartRequired, setRestartRequired] = useState(false)

  const load = useCallback(async () => {
    setLoadState('loading')
    setLoadError('')
    try {
      const res = await getSecretNames()
      setNames(res.names ?? [])
      setLoadState('ready')
    } catch (err) {
      // An unreadable list is NOT an empty list (G5.1).
      setLoadError(err instanceof Error ? err.message : String(err))
      setLoadState('error')
    }
  }, [getSecretNames])

  useEffect(() => { void load() }, [load])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const key = name.trim()
    if (!key || !value || saving) return

    setSaving(true)
    setSaveError('')
    try {
      const res = await putSecrets({ [key]: value })
      // The PUT response carries the full merged list — no second GET.
      setNames(res.names ?? [])
      setRestartRequired(res.restart_required === true)
      setSavedName(key)
      setName('')
      setValue('')
      setLoadState('ready')
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="secrets-panel" aria-labelledby="secrets-title">
      <h2 className="secrets-title" id="secrets-title">Secrets</h2>
      <p className="secrets-hint">
        Values are written to the secrets file at 0600 and never read back.
        Names use UPPER_SNAKE_CASE. A new value only applies after a backend restart.
      </p>

      <form className="secrets-form" onSubmit={handleSubmit}>
        <div className="secrets-field">
          <label className="secrets-label" htmlFor="secret-name">Name</label>
          <input
            id="secret-name"
            className="secrets-input"
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="OPENAI_API_KEY"
            autoComplete="off"
            spellCheck={false}
          />
        </div>
        <div className="secrets-field">
          <label className="secrets-label" htmlFor="secret-value">Value</label>
          <input
            id="secret-value"
            className="secrets-input"
            type="password"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            autoComplete="new-password"
            spellCheck={false}
          />
        </div>
        <button
          type="submit"
          className="btn btn--primary"
          disabled={saving || !name.trim() || !value}
        >
          {saving ? 'Saving…' : 'Save secret'}
        </button>
      </form>

      {saveError && <p className="secrets-error" role="alert">{saveError}</p>}

      {restartRequired && (
        <p className="secrets-restart" role="status">
          {savedName} saved. Restart the backend to apply the new value.
        </p>
      )}

      {loadState === 'loading' && <p className="secrets-hint">Loading secret names…</p>}

      {loadState === 'error' && (
        <div className="secrets-error" role="alert">
          <p className="secrets-error-text">Could not read the secret names: {loadError}</p>
          <button type="button" className="btn btn--secondary btn--small" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      {loadState === 'ready' && (
        names.length === 0 ? (
          <div className="empty-state">
            <h3 className="empty-state-title">No secrets stored yet</h3>
            <p>Add the first key above.</p>
          </div>
        ) : (
          <ul className="secrets-list">
            {names.map((n) => <li key={n} className="secrets-name">{n}</li>)}
          </ul>
        )
      )}
    </section>
  )
}

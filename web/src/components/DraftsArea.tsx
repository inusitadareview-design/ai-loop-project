import { useEffect, useMemo, useState } from 'react'
import type { Draft } from './DraftReview'
import { useAPI } from '../hooks/useAPI'
import './DraftsArea.css'

type SortKey = 'newest' | 'oldest' | 'pipeline'

// DraftList.formatDraftDate wraps new Date() in try/catch, but an invalid string
// does not throw: it yields Invalid Date, every comparison is false and the
// fallback prints "NaNd ago"; null yields the 1970 epoch and a plausible wrong
// "20798d ago" (both measured). Date.parse + isFinite guards both.
function relativeTime(iso: string): string {
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return 'unknown date'
  const mins = Math.floor((Date.now() - t) / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  return `${Math.floor(hours / 24)}d ago`
}

export default function DraftsArea({ refreshSignal }: { refreshSignal?: number }) {
  const { getDrafts, approveDraft, rejectDraft } = useAPI()
  const [drafts, setDrafts] = useState<Draft[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [filter, setFilter] = useState('')
  const [sort, setSort] = useState<SortKey>('newest')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [outputKey, setOutputKey] = useState<string | null>(null)
  const [reason, setReason] = useState('')
  const [actionError, setActionError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [localRefresh, setLocalRefresh] = useState(0)

  useEffect(() => {
    let alive = true
    setLoading(true)
    setError(null)
    getDrafts()
      .then((data) => {
        if (!alive) return
        // The client types this any[]; a non-array payload must never reach .map.
        if (!Array.isArray(data)) {
          setError('Draft list payload is not an array')
          setDrafts([])
          setLoading(false)
          return
        }
        setDrafts(data as Draft[])
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (!alive) return
        setError(err instanceof Error ? err.message : 'Failed to load drafts')
        setLoading(false)
      })
    return () => { alive = false }
  }, [refreshSignal, localRefresh, getDrafts])

  const visible = useMemo(() => {
    const needle = filter.trim().toLowerCase()
    const rows = drafts.filter((d) => !needle || d.pipeline.toLowerCase().includes(needle))
    const byPipeline = (a: Draft, b: Draft) => a.pipeline.localeCompare(b.pipeline)
    const ts = (d: Draft) => {
      const t = Date.parse(d.created_at)
      return Number.isFinite(t) ? t : 0
    }
    return [...rows].sort((a, b) => {
      if (sort === 'pipeline') return byPipeline(a, b)
      const diff = ts(a) - ts(b)
      if (diff !== 0) return sort === 'newest' ? -diff : diff
      return byPipeline(a, b)
    })
  }, [drafts, filter, sort])

  const selected = visible.find((d) => d.id === selectedId) ?? visible[0] ?? null
  // Keys are SORTED and the operator picks: Go marshals maps alphabetically, so
  // Object.keys(...).pop() would claim a stage order the payload does not carry.
  const keys = selected ? Object.keys(selected.all_outputs ?? {}).sort() : []
  const activeKey = outputKey && keys.includes(outputKey) ? outputKey : keys[0] ?? null
  const content = selected && activeKey ? selected.all_outputs[activeKey] : ''

  const act = async (kind: 'approve' | 'reject') => {
    if (!selected || busy) return
    if (kind === 'reject' && reason.trim() === '') {
      setActionError('Please provide a reason for rejection')
      return
    }
    setBusy(true)
    setActionError(null)
    try {
      if (kind === 'approve') await approveDraft(selected.id)
      else await rejectDraft(selected.id, reason.trim())
      setReason('')
      setSelectedId(null)
      setOutputKey(null)
      setLocalRefresh((n) => n + 1)
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="drafts-area">
      <div className="drafts-area-controls">
        <div className="drafts-area-field">
          <label className="drafts-area-label" htmlFor="drafts-filter">Filter by pipeline</label>
          <input
            id="drafts-filter"
            className="drafts-area-input"
            type="text"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="pipeline name"
          />
        </div>
        <div className="drafts-area-field">
          <label className="drafts-area-label" htmlFor="drafts-sort">Sort by</label>
          <select
            id="drafts-sort"
            className="drafts-area-input"
            value={sort}
            onChange={(e) => setSort(e.target.value as SortKey)}
          >
            <option value="newest">Newest first</option>
            <option value="oldest">Oldest first</option>
            <option value="pipeline">Pipeline name</option>
          </select>
        </div>
        <span className="drafts-area-count">{visible.length} of {drafts.length}</span>
      </div>

      {error && <div className="drafts-area-error" role="alert">Failed to load drafts: {error}</div>}
      {loading && drafts.length === 0 && <div className="drafts-area-note">Loading drafts...</div>}
      {!loading && !error && visible.length === 0 && (
        <div className="empty-state">
          <h2 className="empty-state-title">
            {drafts.length === 0 ? 'No drafts pending review' : 'No drafts match this filter'}
          </h2>
        </div>
      )}

      {visible.length > 0 && (
        <div className="drafts-area-body">
          <ul className="drafts-area-queue">
            {visible.map((d) => (
              <li key={d.id}>
                <button
                  type="button"
                  className="drafts-area-item"
                  aria-label={`Open draft ${d.pipeline}`}
                  aria-current={selected?.id === d.id}
                  onClick={() => { setSelectedId(d.id); setOutputKey(null); setActionError(null) }}
                >
                  <strong>{d.pipeline}</strong>
                  <span className="drafts-area-item-meta">{d.stage_id}</span>
                  <span className="drafts-area-item-meta">{relativeTime(d.created_at)}</span>
                </button>
              </li>
            ))}
          </ul>

          {selected && (
            <div className="drafts-area-detail">
              <h3 className="drafts-area-title">{selected.pipeline}</h3>
              <p className="drafts-area-meta">
                Stage {selected.stage_id} · {relativeTime(selected.created_at)} · {selected.filename}
              </p>

              {keys.length > 1 && (
                <div className="drafts-area-field">
                  <label className="drafts-area-label" htmlFor="drafts-output">Output</label>
                  <select
                    id="drafts-output"
                    className="drafts-area-input"
                    value={activeKey ?? ''}
                    onChange={(e) => setOutputKey(e.target.value)}
                  >
                    {keys.map((k) => <option key={k} value={k}>{k}</option>)}
                  </select>
                </div>
              )}
              <pre className="drafts-area-content">{content}</pre>

              {/* Review EVIDENCE verbatim. No PASSED/NEEDS REVIEW badge: the Go
                  self_review decision contract is not verified, and DraftReview's
                  substring match plus auto-pass on absent reasoning is a registered
                  defect. Showing the evidence claims nothing we cannot compute. */}
              {selected.review_criteria && selected.review_criteria.length > 0 && (
                <div className="drafts-area-review">
                  <h4 className="drafts-area-subtitle">Review criteria</h4>
                  <ul className="drafts-area-criteria">
                    {selected.review_criteria.map((c) => <li key={c}>{c}</li>)}
                  </ul>
                  {selected.review_reasoning && (
                    <p className="drafts-area-reasoning">{selected.review_reasoning}</p>
                  )}
                </div>
              )}

              {actionError && <div className="drafts-area-error" role="alert">{actionError}</div>}

              <div className="drafts-area-field">
                <label className="drafts-area-label" htmlFor="drafts-reason">Rejection reason</label>
                <input
                  id="drafts-reason"
                  className="drafts-area-input"
                  type="text"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              </div>
              <div className="drafts-area-actions">
                <button type="button" className="btn btn--success" disabled={busy}
                  onClick={() => { void act('approve') }}>Approve</button>
                <button type="button" className="btn btn--danger" disabled={busy}
                  onClick={() => { void act('reject') }}>Reject</button>
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  )
}

import { useEffect, useRef, useState, useCallback } from 'react'

interface UseTypewriterOptions {
  text: string
  speed?: number        // ms por caractere (default: 25)
  enabled?: boolean     // se false, retorna texto completo imediatamente
  onComplete?: () => void
}

interface UseTypewriterReturn {
  displayedText: string
  isTyping: boolean
  skip: () => void      // mostra o texto completo imediatamente
}

/**
 * useTypewriter simulates character-by-character typing.
 * Sprint 19c — Option A confirmed: frontend-only, toggleable.
 *
 * Behavior:
 * - When `enabled` is true: text appears character by character at `speed` ms each
 * - When `enabled` is false: text appears immediately (no animation)
 * - On text change (e.g., new draft): animation restarts
 * - `skip()` reveals the full text immediately
 * - Handles unmount safely (cancels pending timers)
 *
 * Guardrails: G5.1 (explicit errors), G5.4 (scoped to UI feature)
 */
export function useTypewriter({
  text,
  speed = 25,
  enabled = true,
  onComplete,
}: UseTypewriterOptions): UseTypewriterReturn {
  const [displayedText, setDisplayedText] = useState('')
  const [isTyping, setIsTyping] = useState(false)
  const indexRef = useRef(0)
  const timerRef = useRef<number | null>(null)
  const textRef = useRef(text)

  // Clean up any pending timer on unmount
  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
        timerRef.current = null
      }
    }
  }, [])

  const stopTyping = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
      timerRef.current = null
    }
    setIsTyping(false)
  }, [])

  const skip = useCallback(() => {
    stopTyping()
    setDisplayedText(textRef.current)
    onComplete?.()
  }, [stopTyping, onComplete])

  useEffect(() => {
    // Reset on text change
    textRef.current = text
    indexRef.current = 0
    stopTyping()

    if (!enabled) {
      // Disabled: show full text immediately
      setDisplayedText(text)
      return
    }

    if (text.length === 0) {
      setDisplayedText('')
      return
    }

    setIsTyping(true)
    setDisplayedText('')

    const typeNext = () => {
      const currentIndex = indexRef.current
      if (currentIndex >= text.length) {
        setIsTyping(false)
        timerRef.current = null
        onComplete?.()
        return
      }
      // Append next character
      setDisplayedText(text.slice(0, currentIndex + 1))
      indexRef.current = currentIndex + 1
      timerRef.current = window.setTimeout(typeNext, speed)
    }

    timerRef.current = window.setTimeout(typeNext, speed)

    // Cleanup on effect re-run
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
        timerRef.current = null
      }
    }
  }, [text, speed, enabled, stopTyping, onComplete])

  return { displayedText, isTyping, skip }
}

/**
 * getTypewriterPreference reads the user's typewriter preference from localStorage.
 * Default: true (effect enabled) — matches the "wow factor" expectation.
 */
export function getTypewriterPreference(): boolean {
  try {
    const stored = localStorage.getItem('typewriter_enabled')
    if (stored === 'true' || stored === 'false') {
      return stored === 'true'
    }
  } catch {
    // localStorage unavailable (e.g., SSR, privacy mode) — fall through
  }
  return true
}

/**
 * setTypewriterPreference persists the user's preference.
 */
export function setTypewriterPreference(enabled: boolean): void {
  try {
    localStorage.setItem('typewriter_enabled', enabled ? 'true' : 'false')
  } catch {
    // Ignore — non-critical, fail silently
  }
}
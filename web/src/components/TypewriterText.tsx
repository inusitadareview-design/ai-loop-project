import { useTypewriter } from '../hooks/useTypewriter'

interface TypewriterTextProps {
  text: string
  enabled?: boolean
  speed?: number
  className?: string
  onComplete?: () => void
}

/**
 * TypewriterText renders text character by character with a blinking cursor.
 * Sprint 19c — frontend-only, used inside DraftReview for AI outputs.
 *
 * When disabled, renders the full text immediately (no cursor, no animation).
 */
export default function TypewriterText({
  text,
  enabled = true,
  speed = 25,
  className = '',
  onComplete,
}: TypewriterTextProps) {
  const { displayedText, isTyping, skip } = useTypewriter({
    text,
    speed,
    enabled,
    onComplete,
  })

  return (
    <span
      className={`typewriter-text ${className} ${isTyping ? 'typewriter-text--typing' : ''}`}
      onClick={isTyping ? skip : undefined}
      title={isTyping ? 'Click to skip animation' : undefined}
      role={isTyping ? 'button' : undefined}
    >
      {displayedText}
      {isTyping && <span className="typewriter-cursor" aria-hidden="true">|</span>}
    </span>
  )
}
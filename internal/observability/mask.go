package observability

// MaskSecrets applies the log writer's secret redaction to an arbitrary string.
// Use it for payloads that bypass the logger writer (memory events, API bodies)
// so G2.1 holds outside log sinks as well.
func MaskSecrets(s string) string {
	for _, re := range secretPatterns {
		if re.MatchString(s) {
			s = re.ReplaceAllString(s, redactedPlaceholder)
		}
	}
	return s
}

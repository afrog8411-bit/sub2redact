package redact

// Expose the exact upstream boundary check to the gateway's second pass.
func WholeWord(text string, start, end int) bool { return wholeWord(text, start, end) }

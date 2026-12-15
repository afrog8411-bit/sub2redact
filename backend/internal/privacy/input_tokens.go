package privacy

// Match the five fields understood by openAIInputTokensCountRequest. In
// particular, the native upstream receives the sanitized body as-is, so
// generation options and implicit state must never be accepted or injected.
var inputTokensFields = nativeFields{
	"model": "id", "input": "input", "instructions": "text",
	"tools": "[]responseTool", "tool_choice": "choice",
}

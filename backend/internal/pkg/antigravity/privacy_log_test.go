package antigravity

import (
	"bytes"
	"log"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMalformedToolLogsOmitContent(t *testing.T) {
	const marker = "fixture-239f7c"
	var logs bytes.Buffer
	sink := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(sink)
	const payload = `{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL","content":{"role":"model","parts":[{"text":"` + marker + `"}]}}]}`
	_, _, err := TransformGeminiToClaude([]byte(payload), marker)
	require.NoError(t, err)
	require.NotEmpty(t, NewStreamingProcessor(marker).ProcessLine("data: "+payload))
	buildTools([]ClaudeTool{{Name: marker, Type: "custom"}})
	require.Contains(t, logs.String(), "detected in response")
	require.Contains(t, logs.String(), "detected in stream")
	require.Contains(t, logs.String(), "Skipping invalid custom tool")
	require.NotContains(t, logs.String(), marker)
}

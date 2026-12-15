package privproof

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSnapshot(t *testing.T) {
	commit := strings.Repeat("a", 40)
	dir := t.TempDir()
	bin := filepath.Join(dir, "app")
	receipt := filepath.Join(dir, "private-fixture.json")
	data := []byte("synthetic app")
	require.NoError(t, os.WriteFile(bin, data, 0600))
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	valid := `{
		"schema":"sub2redact-stack-v1","environment":"isolated_synthetic","redis_fsync":"everysec",
		"executable_sha256":"` + digest + `","build":{"commit":"` + commit + `","binary_checked":true,"receipt_match":false,"tested_utc":""},
		"tested_utc":"2026-01-01T02:03:04.100000+00:00","soak":null,
		"stable_key_guard":true,"update_guard":true,"markers_absent":true,"policy_checked":true,"panel_checked":true,"tool_replay":true,
		"metadata_checked":true,"compressed_retry":true,"enhanced_available":true,
		"prefix":{"isolated":true,"distinct_keys":3,"history_bytes":130001,"shared_bytes":131000,"usage_delta":[2,1,1]},
		"count_tokens":{"forwarded":2,"denied":4,"usage_delta":0},
		"responses_ws":{"aliases":3,"successful_turns":6,"denied":6,"local_counts":3,"denied_counts":6,"usage_delta":6},
		"application_log_parts":1,"migrations":310,
		"programming":{"interleaved_tools":2,"turns":2,"usage_rows":2,"mismatched_denied":8,"restored":true},
		"output_check":{"structured":true,"blocked_enum":true,"error_sanitized":true,"usage_delta":2},
		"backup":{"policy_digest_matched":true,"usage_digest_matched":true,"usage":31,"stats_rows":4,"policies":1,"migrations":310},
		"initial_batch":{"users":2,"masked":9,"blocked":1,"usage_rows":9},
		"retry":{"attempts":2,"usage_rows":1},"rate_limit_retry":{"attempts":2,"usage_rows":1},
		"storage":["stdout_stderr","pg_dump","redis_rdb","redis_aof"]
	}`
	expected := Build{Commit: commit, Digest: digest}
	require.Equal(t, expected, snapshot(commit, "", bin))
	require.Equal(t, expected, snapshot(commit, dir, bin))
	require.Equal(t, expected, snapshot(commit, receipt, bin))
	require.Equal(t, Build{Commit: commit}, snapshot(commit, receipt, filepath.Join(dir, "nonexistent")))
	for _, invalid := range []string{"", "{}", "[]", valid + "{}", strings.Repeat(" ", maxReceipt) + valid,
		strings.Replace(valid, digest, strings.Repeat("b", 64), 1),
		strings.Replace(valid, commit, strings.Repeat("c", 40), 1),
		strings.Replace(valid, "2026-01-01", "2026-02-31", 1),
		strings.Replace(valid, "2026-01-01", "3026-02-01", 1),
		strings.Replace(valid, "isolated_synthetic", "live", 1),
		strings.Replace(valid, `"blocked":1`, `"blocked":1,"bl\u006fcked":0`, 1),
		strings.Replace(valid, `"blocked":1`, `"blocked":true`, 1),
		strings.Replace(valid, `"markers_absent":true`, `"markers_absent":"true"`, 1),
		strings.Replace(valid, `"shared_bytes":131000`, `"shared_bytes":130000`, 1),
		strings.Replace(valid, `"successful_turns":6`, `"successful_turns":0`, 1),
		strings.Replace(valid, `"usage_delta":0`, `"usage_delta":1`, 1),
		strings.Replace(valid, `"usage_delta":[2,1,1]`, `"usage_delta":[2,true,1]`, 1),
		strings.Replace(valid, `"soak":null`, `"soak":{}`, 1),
		strings.Replace(valid, `"migrations":310`, `"migrations":311`, 1),
		strings.Replace(valid, `"metadata_checked":true`, `"metadata_checked":false`, 1),
		strings.Replace(valid, `"receipt_match":false`, `"receipt_match":true`, 1),
		strings.Replace(valid, `"redis_aof"`, `"miniredis"`, 1),
	} {
		require.NoError(t, os.WriteFile(receipt, []byte(invalid), 0600))
		require.Equal(t, expected, snapshot(commit, receipt, bin))
	}
	require.NoError(t, os.WriteFile(receipt, []byte(valid), 0600))
	require.Equal(t, Build{Digest: digest}, snapshot("operator path", receipt, bin))
	require.Equal(t, Build{Digest: digest}, snapshot(strings.ToUpper(commit), receipt, bin))
	got := snapshot(commit, receipt, bin)
	require.True(t, got.Match)
	require.Equal(t, "2026-01-01T02:03:04.1Z", got.Tested)
	require.NoError(t, os.WriteFile(bin, []byte("changed"), 0600))
	require.False(t, snapshot(commit, receipt, bin).Match)
}

func TestRunningImage(t *testing.T) {
	got := Snapshot("unknown", "")
	require.Len(t, got.Digest, 64)
	require.Empty(t, got.Commit)
	require.False(t, got.Match)
	require.Empty(t, got.Tested)
}

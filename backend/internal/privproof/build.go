// Package privproof binds a local synthetic functional receipt to the running
// executable. This self-report is neither a signature nor remote attestation.
package privproof

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const maxReceipt = 128 << 10

var revision = regexp.MustCompile(`^[a-f0-9]{40}$`)

type Build struct {
	ImageOCRAvailable bool   `json:"image_ocr_available,omitempty"`
	Commit            string `json:"commit"`
	Digest            string `json:"binary_sha256"`
	Match             bool   `json:"receipt_match"`
	Tested            string `json:"tested_utc"`
}

// Snapshot is called once at startup. A deployment with no receipt or an
// invalid receipt remains available, but must never advertise a match.
func Snapshot(commit, path string) Build {
	executable, err := os.Executable()
	if err != nil {
		return Build{}
	}
	if runtime.GOOS == "linux" {
		// Follow the running image, even if an update has replaced its path.
		executable = "/proc/self/exe"
	}
	return snapshot(commit, path, executable)
}

func snapshot(commit, path, executable string) (build Build) {
	if revision.MatchString(commit) {
		build.Commit = commit
	}
	file, err := os.Open(executable)
	if err != nil {
		return
	}
	defer file.Close()
	hash := sha256.New()
	if n, err := io.Copy(hash, file); err != nil || n == 0 {
		return
	}
	build.Digest = hex.EncodeToString(hash.Sum(nil))
	if path == "" || build.Commit == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxReceipt {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxReceipt+1))
	if err != nil || len(data) > maxReceipt || !utf8.Valid(data) || !gjson.ValidBytes(data) {
		return
	}
	build.Tested = verifiedTime(gjson.ParseBytes(data), build)
	build.Match = build.Tested != ""
	return
}

// Reject ambiguous keys even in nested evidence. Never return arbitrary JSON
// fields, file paths, or failure strings to the public endpoint.
func unique(v gjson.Result, depth int) bool {
	if depth > 20 {
		return false
	}
	if v.Type != gjson.JSON {
		return true
	}
	seen := make(map[string]bool)
	ok := true
	v.ForEach(func(k, value gjson.Result) bool {
		if k.Type == gjson.String {
			if seen[k.Str] {
				ok = false
				return false
			}
			seen[k.Str] = true
		}
		ok = unique(value, depth+1)
		return ok
	})
	return ok
}

func verifiedTime(r gjson.Result, build Build) string {
	if !r.IsObject() || !unique(r, 0) || r.Get("schema").Str != "sub2redact-stack-v1" ||
		r.Get("environment").Str != "isolated_synthetic" || r.Get("redis_fsync").Str != "everysec" ||
		r.Get("executable_sha256").Str != build.Digest || r.Get("build.commit").Str != build.Commit ||
		r.Get("soak").Raw != "null" || r.Get("build.receipt_match").Type != gjson.False ||
		r.Get("build.tested_utc").Raw != `""` {
		return ""
	}
	for _, path := range []string{"build.binary_checked", "stable_key_guard", "update_guard", "markers_absent", "policy_checked",
		"panel_checked", "tool_replay", "metadata_checked", "compressed_retry", "prefix.isolated",
		"programming.restored", "output_check.structured", "output_check.blocked_enum", "output_check.error_sanitized",
		"backup.policy_digest_matched", "backup.usage_digest_matched", "enhanced_available"} {
		if r.Get(path).Type != gjson.True {
			return ""
		}
	}
	for path, expected := range map[string]string{
		"initial_batch.users": "2", "initial_batch.masked": "9", "initial_batch.blocked": "1",
		"initial_batch.usage_rows": "9", "retry.attempts": "2", "retry.usage_rows": "1",
		"rate_limit_retry.attempts": "2", "rate_limit_retry.usage_rows": "1", "prefix.distinct_keys": "3",
		"programming.mismatched_denied": "8", "programming.interleaved_tools": "2", "programming.turns": "2",
		"programming.usage_rows": "2", "output_check.usage_delta": "2", "backup.policies": "1",
		"count_tokens.forwarded": "2", "count_tokens.denied": "4", "count_tokens.usage_delta": "0",
		"responses_ws.aliases": "3", "responses_ws.successful_turns": "6", "responses_ws.denied": "6",
		"responses_ws.local_counts": "3", "responses_ws.denied_counts": "6", "responses_ws.usage_delta": "6",
		"prefix.usage_delta.0": "2", "prefix.usage_delta.1": "1", "prefix.usage_delta.2": "1",
	} {
		if r.Get(path).Raw != expected {
			return ""
		}
	}
	storage := r.Get("storage")
	if !storage.IsArray() || len(storage.Array()) != 4 || storage.Get("0").Str != "stdout_stderr" ||
		storage.Get("1").Str != "pg_dump" || storage.Get("2").Str != "redis_rdb" || storage.Get("3").Str != "redis_aof" {
		return ""
	}
	for path, min := range map[string]int64{"migrations": 310, "application_log_parts": 1, "backup.usage": 31,
		"backup.stats_rows": 4, "prefix.history_bytes": 130000, "prefix.shared_bytes": 130000} {
		n := r.Get(path)
		if n.Type != gjson.Number || n.Int() < min || n.Float() != float64(n.Int()) {
			return ""
		}
	}
	if r.Get("backup.migrations").Raw != r.Get("migrations").Raw ||
		r.Get("prefix.shared_bytes").Int() < r.Get("prefix.history_bytes").Int() || r.Get("prefix.shared_bytes").Int() > 2<<20 ||
		!r.Get("prefix.usage_delta").IsArray() || len(r.Get("prefix.usage_delta").Array()) != 3 {
		return ""
	}
	tested, err := time.Parse(time.RFC3339Nano, r.Get("tested_utc").Str)
	if err != nil || tested.Year() < 2020 || tested.After(time.Now().Add(5*time.Minute)) {
		return ""
	}
	return tested.UTC().Format(time.RFC3339Nano)
}

package privacy

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tiktoken-go/tokenizer"
)

// SUB2REDACT_CACHE_COST=1 go test ./internal/privacy -run '^TestPrivacyCacheCost$' -count=1 -v
// Count message text only, including replayed history. No framing, cache
// discounts, output tokens or billing estimates. A synthetic fixed key makes
// marker tokenization reproducible across runs.
func TestPrivacyCacheCost(t *testing.T) {
	if os.Getenv("SUB2REDACT_CACHE_COST") != "1" {
		t.Skip("opt-in synthetic token measurement")
	}
	codec, err := tokenizer.Get(tokenizer.O200kBase)
	if err != nil {
		t.Fatal("cannot initialize o200k_base")
	}
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	type request struct {
		Model    string    `json:"model"`
		Messages []message `json:"messages"`
	}
	const code = "func sum(xs []int) int { total := 0; for _, x := range xs { total += x }; return total }\n"
	for _, tc := range []struct {
		name                   string
		turns, lines, contacts int
	}{
		{"coding_clean", 8, 4, 0},
		{"coding_sparse", 8, 4, 1},
		{"long_history", 12, 100, 1},
		{"dense_contacts", 4, 0, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := request{Model: "fixture"}
			engine, err := NewEngine(nil).WithDeploymentKey(strings.Repeat("a5", 32))
			if err != nil {
				t.Fatal(err)
			}
			var totalBefore, totalAfter int
			report := func(scope string, before, after int) {
				t.Logf("o200k_base scope=%s turns=%d before=%d after=%d delta=%+d overhead=%+.2f%%", scope, tc.turns, before, after, after-before, 100*float64(after-before)/float64(before))
			}
			for turn := 1; turn <= tc.turns; turn++ {
				prompt := fmt.Sprintf("Review revision %d for edge cases and add tests.\n", turn)
				if tc.lines == 0 {
					prompt = "检查下列联系人信息是否重复。\n"
				}
				if turn == 1 || tc.contacts > 1 {
					for i := 0; i < tc.contacts; i++ {
						if tc.contacts > 1 {
							prompt += fmt.Sprintf("电话：021-55501%d%02d\n", turn, i)
						}
						prompt += fmt.Sprintf("Email: synthetic%drow%d@example.invalid\n", turn, i)
					}
				}
				req.Messages = append(req.Messages, message{"user", prompt})
				raw, err := json.Marshal(req)
				if err != nil {
					t.Fatal("fixture encoding failed")
				}
				x, err := engine.Prepare("chat", raw, 17, 1)
				if err != nil {
					t.Fatalf("prepare failed at turn %d", turn)
				}
				var out request
				err = json.Unmarshal(x.Body, &out)
				x.Close()
				if err != nil || len(out.Messages) != len(req.Messages) {
					t.Fatal("unexpected message structure")
				}
				before, after := 0, 0
				for i, m := range req.Messages {
					clean := out.Messages[i].Content
					if strings.Contains(clean, "021-55501") || strings.Contains(clean, "@example.invalid") || (tc.contacts == 0 && clean != m.Content) {
						t.Fatal("unexpected redaction coverage")
					}
					n, e := codec.Count(m.Content)
					if e != nil {
						t.Fatal("input token count failed")
					}
					before += n
					if clean != m.Content {
						n, e = codec.Count(clean)
						if e != nil {
							t.Fatal("redacted token count failed")
						}
					}
					after += n
				}
				totalBefore += before
				totalAfter += after
				if turn == tc.turns {
					report("last_request", before, after)
					break
				}
				reply := strings.Repeat(code, tc.lines)
				if tc.lines == 0 {
					reply = "本批记录无重复。"
				}
				req.Messages = append(req.Messages, message{"assistant", reply})
			}
			report("all_requests", totalBefore, totalAfter)
		})
	}
}

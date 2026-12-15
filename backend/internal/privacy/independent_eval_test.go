package privacy_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// Reuse the same leak, span boundary, restoration and disposal tests for each
// new set. Emit only case indices and aggregate counts, never sample text.
func TestPrivacyIndependent(t *testing.T) {
	if os.Getenv("PRIVACY_INDEPENDENT") != "1" {
		t.Skip("set PRIVACY_INDEPENDENT=1 to run independent synthetic assessment")
	}
	engine := holdoutEngine()
	if engine == nil {
		t.Fatal("local engine initialization failed")
	}
	type target struct {
		kind string
		goal holdoutGoal
		min  int
	}
	groups := []target{{"phone", holdoutMask, 220}, {"name", holdoutMask, 220}, {"address", holdoutMask, 220},
		{"email", holdoutMask, 220}, {"negative", holdoutKeep, 550}, {"credential", holdoutBlock, 120}}
	data := independentCorpus()
	hash := sha256.New()
	seen := make(map[string]bool)
	for i, c := range data {
		if c.family == "" || c.text == "" || seen[c.text] || !slices.ContainsFunc(groups, func(g target) bool { return c.kind == g.kind }) {
			t.Fatalf("invalid or duplicate sample %d", i)
		}
		seen[c.text] = true
		fmt.Fprintf(hash, "%q %q %q %q\n", c.kind, c.family, c.text, c.want)
	}
	t.Logf("independent corpus=%x local_model=%t n=%d", hash.Sum(nil), os.Getenv("ASTRLINK_TEST_DIR") != "", len(data))
	for _, group := range groups {
		t.Run(group.kind, func(t *testing.T) {
			var stats holdoutStats
			byFamily := make(map[string]holdoutStats)
			labels := make(map[string]bool)
			for i, c := range data {
				if c.kind != group.kind {
					continue
				}
				sample := holdoutSample{parts: []string{c.text}, value: c.text}
				if group.goal == holdoutMask {
					if c.want == "" || strings.Count(c.text, c.want) != 1 {
						t.Fatalf("ambiguous annotation %d", i)
					}
					labels[c.want] = true
					sample.value = c.want
					sample.before, sample.after, _ = strings.Cut(c.text, c.want)
				} else if c.want != "" {
					t.Fatalf("unexpected annotation %d", i)
				}
				var result holdoutStats
				result.evaluate(engine, group.goal, sample)
				stats.add(result)
				sub := byFamily[c.family]
				if !result.passes(group.goal) && (sub.total-sub.hits < 2 || sub.changed < 2 && group.goal == holdoutKeep) {
					t.Logf("first discrepancy index=%d family=%s %s", i, c.family, result.report(group.goal))
				}
				sub.add(result)
				byFamily[c.family] = sub
			}
			t.Logf("independent kind=%s families=%d %s", group.kind, len(byFamily), stats.report(group.goal))
			if stats.total < group.min || group.goal == holdoutMask && (len(byFamily) < 8 || len(labels) < group.min) {
				t.Fatalf("insufficient independent coverage (%d unique labels)", len(labels))
			}
			if !stats.passes(group.goal) {
				t.Error("quality threshold not met")
			}
		})
	}
}

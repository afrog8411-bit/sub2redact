package middleware

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const capacityDomain = "@synthetic-redaction-fixture.com"

// Generate exact wire sizes before starting the timer. Separate messages let
// the scanner reuse history even though the last turn changes on every POST.
func capacityFixture(kib, workers, i int, warm bool) (string, string) {
	seed := uint64(kib*100 + workers)
	tag := func(n int) string {
		r := rand.New(rand.NewPCG(seed, uint64(n)))
		var s [12]byte
		for j := range s {
			s[j] = 'a' + byte(r.IntN(26))
		}
		return string(s[:])
	}
	history := i
	if warm {
		history = 1000
	}
	const head = `{"model":"fixture","messages":[{"role":"system","content":"Review the following patch for `
	const middle = `"},{"role":"user","content":"`
	const tail = `"}]}`
	prefix := head + tag(history) + `. `
	turn := `请检查分页边界和空列表，保留接口签名。Email: ` + tag(2000+i) + capacityDomain
	const code = `func page(items []string, start, limit int) []string { end := min(start+limit, len(items)); return items[start:end] } `
	n := kib*1024 - len(prefix) - len(middle) - len(turn) - len(tail)
	return prefix + strings.Repeat(code, n/len(code)+1)[:n] + middle + turn + tail, turn
}

func TestPrivacyHTTPCapacity(t *testing.T) {
	if os.Getenv("PRIVACY_HTTP_CAPACITY") != "1" {
		t.Skip("opt in with PRIVACY_HTTP_CAPACITY=1")
	}
	if runtime.GOMAXPROCS(0) != 3 || debug.SetMemoryLimit(-1) != 1536<<20 {
		t.Fatal("set GOMAXPROCS=3 GOMEMLIMIT=1536MiB")
	}
	rules := privacy.NewEngine(nil)
	for _, kib := range []int{1, 4, 32, 128} {
		for _, workers := range []int{1, 4, 8} {
			for _, mode := range []string{"direct", "cold", "warm"} {
				t.Run(fmt.Sprintf("%dKiB/%d/%s", kib, workers, mode), func(t *testing.T) {
					engine := rules
					if mode == "direct" {
						engine = nil
					}
					measurePrivacyHTTP(t, engine, kib, workers, mode == "warm")
				})
			}
		}
	}
	if dir := os.Getenv("ASTRLINK_TEST_DIR"); dir != "" {
		t.Run("enhanced", func(t *testing.T) {
			detect, err := privacy.LoadModel(dir)
			if err != nil {
				t.Fatal(err)
			}
			measurePrivacyHTTP(t, privacy.NewEngine(detect), 1, 1, false)
		})
	}
}

func measurePrivacyHTTP(t *testing.T, engine *privacy.Engine, kib, workers int, warm bool) {
	const path = "/v1/chat/completions"
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 1, UserID: 1}) })
	if engine != nil {
		router.Use(PrivacyResponse(), PrivacyWithEngine(engine))
	}
	router.POST(path, func(c *gin.Context) {
		b, err := io.ReadAll(c.Request.Body)
		turn := gjson.GetBytes(b, "messages.1.content").String()
		if err != nil || (engine != nil && (bytes.Contains(b, []byte(capacityDomain)) || !strings.Contains(turn, "[[SR:"))) {
			c.AbortWithStatus(500)
			return
		}
		c.JSON(200, gin.H{"choices": []gin.H{{"message": gin.H{"content": turn}}}})
	})
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()
	client.Timeout = 15 * time.Second
	client.Transport.(*http.Transport).MaxIdleConnsPerHost = workers
	post := func(body, turn string) error {
		res, err := client.Post(server.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			return err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 || gjson.GetBytes(b, "choices.0.message.content").String() != turn {
			return fmt.Errorf("HTTP %d or incorrect round trip", res.StatusCode)
		}
		return nil
	}
	if err := post(capacityFixture(kib, workers, 0, warm)); err != nil {
		t.Fatal(err)
	}
	const samples = 40
	var bodies, turns [samples]string
	var latency [samples]time.Duration
	for i := range bodies {
		bodies[i], turns[i] = capacityFixture(kib, workers, i+1, warm)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < samples; i += workers {
				now := time.Now()
				if err := post(bodies[i], turns[i]); err != nil {
					t.Error(err)
					return
				}
				latency[i] = time.Since(now)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if t.Failed() {
		return
	}
	slices.Sort(latency[:])
	t.Logf("%s n=%d p95=%.3fms req/s=%.1f alloc=%.1fKiB/req endHeap=%.1fMiB", t.Name(), samples, float64(latency[(samples*95+99)/100-1])/1e6, samples/elapsed.Seconds(), float64(after.TotalAlloc-before.TotalAlloc)/samples/1024, float64(after.HeapAlloc)/(1<<20))
}

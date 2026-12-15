package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	post := func(body, turn string, started time.Time, first *time.Duration) error {
		*first = -1 // A callback within one clock tick can measure zero.
		trace := &httptrace.ClientTrace{GotFirstResponseByte: func() { *first = time.Since(started) }}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), http.MethodPost, server.URL+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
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
	warmBody, warmTurn := capacityFixture(kib, workers, 0, warm)
	if err := post(warmBody, warmTurn, time.Now(), new(time.Duration)); err != nil {
		t.Fatal(err)
	}
	const samples = 104
	var first [samples]time.Duration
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
				if err := post(bodies[i], turns[i], now, &first[i]); err != nil {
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
	zero := 0
	for i, d := range first {
		if d < 0 || d > latency[i] {
			t.Fatalf("sample %d first byte %v, total %v", i, d, latency[i])
		}
		if d == 0 {
			zero++
		}
	}
	slices.Sort(latency[:])
	slices.Sort(first[:])
	pct := func(v []time.Duration, q int) float64 { return float64(v[(len(v)*q+99)/100-1]) / 1e6 }
	t.Logf("%s n=%d p50=%.3fms p95=%.3fms p99=%.3fms first50=%.3fms first95=%.3fms first99=%.3fms req/s=%.1f alloc=%.1fKiB/req endHeap=%.1fMiB zeroTicks=%d", t.Name(), samples, pct(latency[:], 50), pct(latency[:], 95), pct(latency[:], 99), pct(first[:], 50), pct(first[:], 95), pct(first[:], 99), samples/elapsed.Seconds(), float64(after.TotalAlloc-before.TotalAlloc)/samples/1024, float64(after.HeapAlloc)/(1<<20), zero)
}

// Exercise the real model limiter and the last text field over loopback HTTP.
func TestPrivacyModelBurst(t *testing.T) {
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		t.Skip("requires pinned INT8 model")
	}
	detect, err := privacy.LoadModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(PrivacyResponse(), PrivacyWithEngine(privacy.NewEngine(detect)))
	const path = "/v1/chat/completions"
	var calls atomic.Int32
	router.POST(path, func(c *gin.Context) {
		calls.Add(1)
		b, e := io.ReadAll(c.Request.Body)
		turn := gjson.GetBytes(b, "messages.1.content").String()
		if e != nil || bytes.Contains(b, []byte(capacityDomain)) || !strings.Contains(turn, "[[SR:") {
			c.AbortWithStatus(500)
			return
		}
		c.JSON(200, gin.H{"choices": []gin.H{{"message": gin.H{"content": turn}}}})
	})
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()
	client.Timeout = 30 * time.Second
	post := func(kib, i int) int {
		body, turn := capacityFixture(kib, 4, i, false)
		res, e := client.Post(server.URL+path, "application/json", strings.NewReader(body))
		if e != nil {
			t.Error(e)
			return 0
		}
		defer res.Body.Close()
		b, e := io.ReadAll(res.Body)
		if e != nil {
			t.Error(e)
			return 0
		}
		switch res.StatusCode {
		case 200:
			if gjson.GetBytes(b, "choices.0.message.content").String() != turn {
				t.Error("wrong restored tail")
			}
		case 503:
			if gjson.GetBytes(b, "error.type").String() != "privacy_unavailable" {
				t.Error("unexpected rejection")
			}
		default:
			t.Errorf("status %d", res.StatusCode)
		}
		return res.StatusCode
	}
	if post(32, 0) != 503 || calls.Load() != 0 {
		t.Fatal("oversize request reached handler")
	}
	rounds := 1
	if os.Getenv("PRIVACY_HTTP_CAPACITY") == "1" {
		rounds = 26
	}
	type outcome struct {
		code    int
		elapsed time.Duration
	}
	var accepted, rejected []time.Duration
	for round := range rounds {
		start := make(chan struct{})
		results := make(chan outcome, 4)
		for i := range 4 {
			go func() {
				<-start
				begin := time.Now()
				status := post(4, 4*round+i+1)
				results <- outcome{status, time.Since(begin)}
			}()
		}
		close(start)
		for range 4 {
			r := <-results
			switch r.code {
			case 200:
				accepted = append(accepted, r.elapsed)
			case 503:
				rejected = append(rejected, r.elapsed)
			}
		}
		if len(accepted)+len(rejected) != 4*(round+1) || int(calls.Load()) != len(accepted) {
			t.Fatal("unexpected overload accounting")
		}
	}
	if len(accepted) == 0 || len(rejected) == 0 {
		t.Fatal("expected both successful and overloaded requests")
	}
	for status, values := range map[int][]time.Duration{200: accepted, 503: rejected} {
		slices.Sort(values)
		pct := func(q int) time.Duration { return values[(len(values)*q+99)/100-1] }
		t.Logf("HTTP %d n=%d p50=%v p95=%v p99=%v", status, len(values), pct(50), pct(95), pct(99))
	}
	if post(1, rounds*4+1) != 200 || int(calls.Load()) != len(accepted)+1 {
		t.Fatal("model did not recover")
	}
}

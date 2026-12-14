package localprobe

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOperatorBoundary(t *testing.T) {
	const email = "sub2-probe@outlook.com"
	raw := "visible purpose: contact " + email
	received := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		received <- body["text"]
		io.WriteString(w, body["text"])
	}))
	defer server.Close()
	send := func(s string) string {
		b, _ := json.Marshal(map[string]string{"text": s})
		res, e := server.Client().Post(server.URL, "application/json", strings.NewReader(string(b)))
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		out, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != 200 {
			t.Fatal("capture failed")
		}
		return string(out)
	}
	send(raw)
	if <-received != raw {
		t.Fatal("control failed")
	}
	x, err := prepare(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer x.close()
	echo := send(x.wire)
	seen := <-received
	if strings.Contains(seen, email) || !strings.Contains(seen, "visible purpose") || x.restore(echo) != raw {
		t.Fatal("boundary or echo failed")
	}
}
func TestIsolation(t *testing.T) {
	const s = "alice-probe@outlook.com"
	a, e := prepare(s, nil)
	if e != nil {
		t.Fatal(e)
	}
	b, e := prepare(s, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer b.close()
	if a.wire == b.wire || a.restore(a.wire) != s || b.restore(a.wire) != a.wire {
		t.Fatal("cross-request restore")
	}
	w := a.wire
	a.close()
	if a.restore(w) != w {
		t.Fatal("mapping survived close")
	}
}
func TestParallel(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := fmt.Sprintf("synthetic-%d@outlook.com", i)
			x, e := prepare(s, nil)
			if e != nil {
				t.Error(e)
				return
			}
			defer x.close()
			if strings.Contains(x.wire, s) || x.restore(x.wire) != s {
				t.Error("wrong mapping")
			}
		}(i)
	}
	wg.Wait()
}
func TestTerms(t *testing.T) {
	s := "项目：南风样例"
	x, err := prepare(s, []string{"南风样例"})
	if err != nil {
		t.Fatal(err)
	}
	defer x.close()
	y, err := prepare(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer y.close()
	if x.wire == s || y.wire != s || x.restore(x.wire) != s {
		t.Fatal("word scope")
	}
}
func TestBlock(t *testing.T) {
	for _, s := range []string{"[[SR:untrusted]]", "API_KEY=sk-" + strings.Repeat(fmt.Sprintf("a%db%dC%dD%d", 1, 2, 3, 4), 5)} {
		if x, e := prepare(s, nil); e == nil || x != nil {
			t.Fatal("expected refusal")
		}
	}
}

func TestLatency(t *testing.T) {
	for _, size := range []int{4096, 32768, 131072} {
		for _, workers := range []int{1, 4} {
			const tail = "\nContact: latency-check@outlook.com"
			results := make(chan time.Duration, 100*workers)
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < 105; i++ {
						seed := fmt.Sprintf("func add%d_%d(i int) int {return i + 1}\n", w, i)
						s := strings.Repeat(seed, size/len(seed)+1)[:size-len(tail)] + tail
						start := time.Now()
						x, e := prepare(s, nil)
						if e != nil {
							t.Error(e)
							return
						}
						out := x.restore(x.wire)
						sent := x.wire
						x.close()
						elapsed := time.Since(start)
						if out != s || strings.Contains(sent, "latency-check@outlook.com") {
							t.Error("tail or restore failed")
							return
						}
						if i >= 5 {
							results <- elapsed
						}
					}
				}()
			}
			wg.Wait()
			close(results)
			var times []time.Duration
			for d := range results {
				times = append(times, d)
			}
			if len(times) != 100*workers {
				t.Fatal("missing observations")
			}
			slices.Sort(times)
			t.Logf("%d bytes workers=%d p95=%s", size, workers, times[95*workers-1])
		}
	}
}

func TestKnownLimits(t *testing.T) {
	const s = "公司：上海星辰科技有限公司，邮箱：demo@example.com"
	x, err := prepare(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer x.close()
	if x.wire != s {
		t.Fatal("re-evaluate documented rule exceptions")
	}
}

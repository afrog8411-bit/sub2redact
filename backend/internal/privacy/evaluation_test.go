package privacy

import (
	"fmt"
	"github.com/tidwall/gjson"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrivacyConcurrentCorpus(t *testing.T) {
	e := NewEngine(nil)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			addr := fmt.Sprintf("sample-%d@outlook.com", i)
			b := []byte(fmt.Sprintf(`{"input":%q,"model":"fixture"}`, addr))
			x, err := e.Prepare("responses", b, int64(i+1), 1)
			if err != nil {
				t.Error(err)
				return
			}
			defer x.Close()
			wire := gjson.GetBytes(x.Body, "input").Str
			if strings.Contains(wire, addr) || x.Restore(wire) != addr {
				t.Error("request isolation")
			}
		}(i)
	}
	wg.Wait()
}
func TestPrivacyQuality(t *testing.T) {
	if os.Getenv("PRIVACY_EVAL") == "" {
		t.Skip("set PRIVACY_EVAL=1 for synthetic evaluation")
	}
	e := NewEngine(nil)
	if dir := os.Getenv("ASTRLINK_TEST_DIR"); dir != "" {
		d, err := LoadModel(dir)
		if err != nil {
			t.Fatal(err)
		}
		e = NewEngine(d)
	}
	for _, kind := range []string{"phone", "email", "name", "address", "credential", "code"} {
		n := 200
		if kind == "code" {
			n = 500
		}
		if kind == "credential" {
			n = 100
		}
		pass := 0
		blocked := 0
		for i := 0; i < n; i++ {
			var text, value string
			switch kind {
			case "phone":
				value = fmt.Sprintf("138%08d", i)
				text = "联系电话：" + value
			case "email":
				value = fmt.Sprintf("demo-%d@outlook.com", i)
				text = "邮箱：" + value
			case "name":
				value = string([]rune("李陈王张赵孙周徐郑林")[i%10]) + string([]rune("春秋海溪雨夏清玉晓东")[i/10%10]) + string([]rune("明芳")[i/100])
				text = "收件人姓名：" + value
			case "address":
				value = fmt.Sprintf("上海市浦东新区样本路%d号", i+1)
				text = "收件地址：" + value
			case "credential":
				text = fmt.Sprintf("API_KEY=sk-%s%03d", strings.Repeat("Sample12", 5), i)
			case "code":
				text = fmt.Sprintf("func getOrder%d() int64 {return %d}", i, 12000000000+i)
			}
			x, err := e.Prepare("responses", []byte(fmt.Sprintf(`{"model":"fixture","input":%q}`, text)), 1, 1)
			if err != nil {
				blocked++
				if kind == "credential" && err == ErrBlocked {
					pass++
				}
				continue
			}
			sent := gjson.GetBytes(x.Body, "input").Str
			prefix := strings.TrimSuffix(text, value)
			token, ok := strings.CutPrefix(sent, prefix)
			if (kind == "code" && sent == text) || (value != "" && ok && markerLen(token) == len(token) && strings.HasPrefix(token, markerStart) && !strings.Contains(sent, value) && x.Restore(sent) == text) {
				pass++
			}
			x.Close()
		}
		t.Logf("%s correct=%d/%d blocked=%d", kind, pass, n, blocked)
		threshold := 95
		switch kind {
		case "credential":
			threshold = 100
		case "code":
			threshold = 99
		case "name", "address":
			if os.Getenv("ASTRLINK_TEST_DIR") == "" {
				t.Log("Chinese model absent; category not qualified")
				continue
			}
		}
		if pass*100 < n*threshold {
			t.Errorf("%s below required %d%% exact outcomes", kind, threshold)
		}
	}
}
func TestPrivacyCapacity(t *testing.T) {
	if os.Getenv("PRIVACY_EVAL") == "" {
		t.Skip("opt-in throughput test")
	}
	e := NewEngine(nil)
	for _, kib := range []int{1, 4, 32, 128} {
		for _, workers := range []int{1, 4, 8} {
			const runs = 100
			cost := make([]time.Duration, runs)
			var wg sync.WaitGroup
			start := time.Now()
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					for i := w; i < runs; i += workers {
						s := strings.Repeat("func add(x int) int {return x+1} ", kib*1024/33) + fmt.Sprintf(" Email: test%d@outlook.com", i)
						b := []byte(fmt.Sprintf(`{"model":"fixture","input":%q}`, s))
						now := time.Now()
						x, err := e.Prepare("responses", b, int64(w+1), 1)
						if err != nil {
							t.Error(err)
							return
						}
						wire := gjson.GetBytes(x.Body, "input").Str
						if strings.Contains(wire, "@outlook.com") || x.Restore(wire) != s {
							t.Error("tail or restore")
						}
						x.Close()
						cost[i] = time.Since(now)
					}
				}(w)
			}
			wg.Wait()
			slices.Sort(cost)
			t.Logf("procs=%d size=%dKiB workers=%d p50=%s p95=%s p99=%s rps=%.1f", runtime.GOMAXPROCS(0), kib, workers, cost[49], cost[94], cost[98], runs/time.Since(start).Seconds())
		}
	}
}

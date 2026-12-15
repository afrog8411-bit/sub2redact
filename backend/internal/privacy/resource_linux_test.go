package privacy

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Run each mode in its own fresh Linux process. CPU includes all Go workers.
// Maxrss is a process high-water mark, not per-request allocation.
func TestPrivacyResourceProbe(t *testing.T) {
	mode := os.Getenv("PRIVACY_RESOURCE_MODE")
	if mode == "" {
		t.Skip("opt in to isolated Linux measurements")
	}
	require.Contains(t, []string{"standard", "cold", "warm"}, mode)
	const n = 105
	var bodies [n][]byte
	const email = "synthetic-probe@example.invalid"
	const code = "func add(x int) int {return x+1} "
	for i := range bodies {
		history := i
		if mode == "warm" {
			history = 0
		}
		bodies[i] = []byte(fmt.Sprintf(`{"model":"fixture","messages":[{"role":"system","content":"Review revision %03d %s"},{"role":"user","content":"Step %03d: %s"}]}`, history, strings.Repeat(code, 119), i, email))
	}
	dir := ""
	if mode != "standard" {
		dir = os.Getenv("ASTRLINK_TEST_DIR")
		require.NotEmpty(t, dir)
	}
	runtime.GC()
	usage := func() (float64, int64) {
		var u syscall.Rusage
		require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &u))
		return float64(u.Utime.Nano()+u.Stime.Nano()) / 1e6, int64(u.Maxrss)
	}
	_, base := usage()
	e, err := NewGatewayEngine(dir, "")
	require.NoError(t, err)
	check := func(i int) {
		x, err := e.Prepare("chat", bodies[i], 17, 2)
		require.NoError(t, err)
		defer x.Close()
		reply := gjson.GetBytes(x.Body, "messages.1.content").Str
		require.NotContains(t, reply, "@example.invalid")
		require.Equal(t, fmt.Sprintf("Step %03d: %s", i, email), x.Restore(reply))
	}
	_, loaded := usage()
	check(0)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cpu, _ := usage()
	start := time.Now()
	for i := 1; i < n; i++ {
		check(i)
	}
	wall := time.Since(start)
	stop, peak := usage()
	runtime.ReadMemStats(&after)
	t.Logf("mode=%s bytes=%d requests=%d CPU_ms_per_request=%.3f wall_ms_per_request=%.3f peak_MiB_before=%.2f after_load=%.2f after_run=%.2f alloc_KiB_per_request=%.2f", mode, len(bodies[0]), n-1, (stop-cpu)/(n-1), float64(wall.Microseconds())/(n-1)/1000, float64(base)/1024, float64(loaded)/1024, float64(peak)/1024, float64(after.TotalAlloc-before.TotalAlloc)/1024/(n-1))
}

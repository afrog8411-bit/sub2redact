package privacy

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func BenchmarkPrivacyLongTail(b *testing.B) {
	for _, fixture := range []struct{ name, unit string }{
		{"code", "func add(x int) int {return x+1} "},
		{"mixed", "func add(x int) int {return x+1} // 备注：请记录输入。\n"},
		{"name", "请确认姓名必填，地址格式需审核。\n"},
		{"multiple", "func step() { count++ } // 备注：请记录输入。\n"},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			e := NewEngine(nil)
			const tail = "synthetic-tail@example.invalid"
			context := strings.Repeat(fixture.unit, (128<<10)/len(fixture.unit))
			if fixture.name == "multiple" {
				context += " 联系人：上官知明，电话：021-55501234"
			}
			bodies := make([][]byte, 32)
			for i := range bodies {
				bodies[i] = []byte(fmt.Sprintf(`{"model":"fixture","input":%q}`, fmt.Sprintf("%d %s Contact: %s", i, context, tail)))
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(bodies[0])))
			for i := 0; b.Loop(); i++ {
				x, err := e.Prepare("responses", bodies[i%len(bodies)], 17, 1)
				if err != nil || !x.Active() || bytes.Contains(x.Body, []byte(tail)) ||
					fixture.name == "multiple" && (x.Count() != 3 || bytes.Contains(x.Body, []byte("上官")) || bytes.Contains(x.Body, []byte("55501234"))) {
					b.Fatalf("tail check failed: %v", err)
				}
				x.Close()
			}
		})
	}
}

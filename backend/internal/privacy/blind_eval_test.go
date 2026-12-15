package privacy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

// Each family has 25 cases. Keep these separate from rule development fixtures.
var blindFamilies = map[string][]string{
	"name":    {"麻烦让%s签收。", "承办人 | %s | 已审", "我是%s，想改签。", "明早和%s一起去。", "会议纪要\n记录：%s\n完", `{"经办":"%s"}`, "%s同学请留步。", "请转交给 %s，谢谢！"},
	"address": {"搬到了%s，欢迎来玩。", "退货请寄往 %s。", "目的地 | %s | 次日达", "上门地点\n%s\n请敲门", `{"住址":"%s"}`, "在%s附近碰头。", "%s 是我的新家。", "发票寄到「%s」即可。"},
	"email":   {"抄送 %s，谢谢。", "回执发到%s即可。", "通知 <%s> 已发送", "投稿\n%s\n截止周五", `{"mail":"%s"}`, "联系我（%s）。", "%s 是新邮箱。", "备份地址 | %s | 启用"},
	"phone":   {"回拨 %s，谢谢。", "遇事打%s找我。", "预约热线（%s）", "改签请拨\n%s\n仅限工作日", `{"tel":"%s"}`, "短信发到%s。", "%s 是备用号码。", "值班手机 | %s | 夜班"},
	"code": {
		`const batch = 17000000000%d;`, `SELECT * FROM jobs WHERE seq = 139000000%d;`, `cache[%d] = time.Unix(1700000000, 0)`, `{"version":"1.2.%d","port":8080}`,
		`@Retry(%d) public void refresh() {}`, `#define BUFFER_%d (1u << 20)`, `fn next(x: u32) -> u32 { x + %d }`, `assert total == 0xAABB00 + %d`,
		`// 地址偏移量为 %d 字节`, `fmt.Println("姓名不能为空", %d)`, `echo "build-%d" >> build.log`, `import {v%d} from "@app/core"`,
		`const re%d = /[a-z]+@[a-z]+/i;`, `div:nth-child(%d) { color: #abcdef; }`, `GET /v2/items?page=%d HTTP/1.1`, `let size = 1024 * %d // 单位为 KB`,
		`git checkout -b fix/issue-%d`, `if (email.length > %d) throw Error("邮箱太长");`, `<button data-id="%d">保存</button>`, `SELECT DATE '2026-01-%02d';`,
	},
	"credential": {"服务密钥：sk-%s", `{"api_key":"sk-%s"}`, "Authorization: Bearer %s", "export ACCESS_TOKEN='%s'"},
}

func blindSample(kind, family string, i int) (text, gold string) {
	switch kind {
	case "name":
		surname := strings.Fields("吴 沈 何 方 吕 魏 谢 许 欧阳 司马")[i%10]
		given := strings.Fields("宁 乔 竹 凡 悦 安然 之遥 知微 若水 晴川 以恒 念初 亦航 书言 乐瑶 云舟 语桐 嘉禾 远山 子昂")[i/10]
		gold = surname + given
	case "address":
		f := []string{"江苏省南京市鼓楼区青橙街%d号", "杭州市西湖区松灯巷%d号3幢201室", "成都市武侯区月芽苑%d栋", "广东省云岚县溪木镇杏花村%d组", "天津市和平区新柳里%d号楼2门", "武汉市洪山区纱桥路%d号B座", "南宁市青秀区星珀大厦%d层", "西安市雁塔区晴溪南路%d号院"}
		gold = fmt.Sprintf(f[i%len(f)], i+1)
	case "email":
		f := []string{"box.%d@example.org", "mail+%d@qa.example.net", "note_%d@example.cn.invalid", "Q-%d@EXAMPLE.COM"}
		gold = fmt.Sprintf(f[i%len(f)], i+1)
	case "phone":
		n := fmt.Sprintf("%d%08d", []int{135, 157, 186, 199, 177}[i%5], (i+1)*391357)
		gold = []string{n, "+86 " + n, n[:3] + "-" + n[3:7] + "-" + n[7:], n[:3] + " " + n[3:7] + " " + n[7:]}[i%4]
	case "code":
		return fmt.Sprintf(family, i%25+1), ""
	case "credential":
		digest := sha256.Sum256([]byte(fmt.Sprintf("offline-fixture-%d", i)))
		return fmt.Sprintf(family, fmt.Sprintf("Synthetic%x", digest[:20])), ""
	}
	return fmt.Sprintf(family, gold), gold
}

var blindMarker = regexp.MustCompile(`\{\{(?:EMAIL|PHONE|PERSON|ADDRESS|TERM)_[a-z2-7]{8}\}\}`)

type blindStats struct {
	tp, fp, fn, correct, blocked, errors, changed, raw int
}

func (s *blindStats) score(e *Engine, kind, text, gold string) {
	body, err := json.Marshal(map[string]string{"model": "fixture", "input": text})
	if err != nil {
		panic(err)
	}
	x, err := e.Prepare("responses", body, 1, 1)
	if err != nil {
		if err == ErrBlocked {
			s.blocked++
			if kind == "credential" {
				s.correct++
			}
		} else {
			s.errors++
		}
		if gold != "" {
			s.fn++
		}
		return
	}
	defer x.Close()
	wire := gjson.GetBytes(x.Body, "input").Str
	if x.Restore(wire) != text {
		s.errors++
		if gold != "" {
			s.fn++
		}
		return
	}
	if wire != text {
		s.changed++
	}
	if kind == "credential" || kind == "code" {
		if wire == text {
			s.raw++
			if kind == "code" {
				s.correct++
			}
		}
		if kind == "code" {
			s.fp += len(blindMarker.FindAllStringIndex(wire, -1))
		}
		return
	}
	if strings.Contains(wire, gold) {
		s.raw++
	}
	// Compare actual emitted occurrences, including extra masks and split spans.
	start := strings.Index(text, gold)
	spans := blindMarker.FindAllStringIndex(wire, -1)
	delta, match := 0, false
	for _, span := range spans {
		token := wire[span[0]:span[1]]
		value := x.Restore(token)
		if span[0]+delta == start && value == gold {
			match = true
			s.tp++
		} else {
			s.fp++
		}
		delta += len(value) - len(token)
	}
	if !match {
		s.fn++
	} else if len(spans) == 1 {
		s.correct++
	}
}

func TestPrivacyBlindEval(t *testing.T) {
	if os.Getenv("PRIVACY_BLIND_EVAL") != "1" {
		t.Skip("opt-in local AstrLink evaluation")
	}
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		t.Fatal("ASTRLINK_TEST_DIR required")
	}
	detect, err := LoadModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(detect)
	seen := map[string]bool{}
	for _, kind := range []string{"name", "address", "email", "phone", "code", "credential"} {
		var s blindStats
		var exact []int
		for j, f := range blindFamilies[kind] {
			before := s.correct
			for k := 0; k < 25; k++ {
				text, gold := blindSample(kind, f, j*25+k)
				if seen[text] || (gold != "" && strings.Count(text, gold) != 1) {
					t.Fatalf("invalid fixture %s/%d/%d", kind, j, k)
				}
				seen[text] = true
				s.score(e, kind, text, gold)
			}
			exact = append(exact, s.correct-before)
		}
		n := len(exact) * 25
		t.Logf("%s n=%d exact=%d families=%v TP=%d FP=%d FN=%d blocked=%d errors=%d changed=%d raw=%d", kind, n, s.correct, exact, s.tp, s.fp, s.fn, s.blocked, s.errors, s.changed, s.raw)
		threshold := 95
		switch kind {
		case "code":
			threshold = 99
		case "credential":
			threshold = 100
		default:
			if s.tp == 0 || 100*s.tp < 95*(s.tp+s.fp) || 100*s.tp < 95*(s.tp+s.fn) {
				t.Errorf("%s precision or recall below 95%%", kind)
			}
		}
		if s.errors != 0 || s.correct*100 < n*threshold {
			t.Errorf("%s requires %d%% exact outcomes and zero errors", kind, threshold)
		}
	}
}

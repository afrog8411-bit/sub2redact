package privacy_test

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
)

// 本地合成留出集。PRIVACY_HOLDOUT=1 时运行，ASTRLINK_TEST_DIR 可指定本地模型。
// 固定家族顺序和序号即可复现，不读样本库，也不把正文、令牌或底层错误写入日志。
// 单家族排查示例：go test -v -count=1 ./internal/privacy -run '^TestPrivacyHoldout$/^phone$/^fullwidth$'
const holdoutPerFamily = 25

type holdoutGoal int

const (
	holdoutMask holdoutGoal = iota
	holdoutKeep
	holdoutBlock
	holdoutProtect // 跨段敏感内容允许安全阻断
)

type holdoutGroup struct {
	name     string
	goal     holdoutGoal
	split    bool
	families []holdoutFamily
}

// 每个模板只有一个 §，标注范围来自构造时的插入位置，不用检测器反推。
// 对负例而言，整个模板连同插入字段都必须保持原样。
type holdoutFamily struct {
	name      string
	value     func(int) string
	templates []string
}

func holdoutFamilies() []holdoutGroup {
	f := func(name string, value func(int) string, templates ...string) holdoutFamily {
		return holdoutFamily{name, value, templates}
	}
	wide := func(value func(int) string) func(int) string {
		return func(i int) string {
			return strings.Map(func(r rune) rune {
				if r >= '!' && r <= '~' {
					return r + 0xfee0
				}
				return r
			}, value(i))
		}
	}
	phone := func(i int) string {
		prefix := []string{"135", "158", "166", "173", "186", "199"}
		return fmt.Sprintf("%s%08d", prefix[i%len(prefix)], (41372609+98731*i)%100000000)
	}
	dashed := func(i int) string {
		p := phone(i)
		return p[:3] + "-" + p[3:7] + "-" + p[7:]
	}
	intl := func(i int) string {
		p := phone(i)
		return "+86 " + p[:3] + " " + p[3:7] + " " + p[7:]
	}
	glyph := func(s string, i int) string {
		r := []rune(s)
		return string(r[i%len(r)])
	}
	surname := func(i int) string { return glyph("林陶曹叶崔孟邵周许郑余何朱梁沈宋罗邓彭韩", i) }
	given := func(i int) string {
		return glyph("景言澄逸芷潇书宇弈沐清妍皓黎语奕梓", i/5) + glyph("岚禾彤柠川安遥明栩羽舟珂玥宁雪晨松琦", i*7)
	}
	name := func(i int) string { return surname(i) + given(i) }
	short := func(i int) string {
		return surname(i) + glyph("骏妍航哲楠韵涛跃琼谦杨妤佳青卓欣锐", i)
	}
	compound := func(i int) string {
		last := []string{"欧阳", "司马", "上官", "诸葛", "夏侯"}
		return last[i%len(last)] + given(i)
	}
	address := func(i int) string {
		region := []string{"湖北省武汉市洪山区", "浙江省杭州市拱墅区", "四川省成都市武侯区", "广东省广州市天河区", "北京市海淀区"}
		road := []string{"澄叶北路", "拾星街", "映桐东路", "岚川巷", "听雨大道", "云笺路"}
		return fmt.Sprintf("%s%s%d号%d栋%d室", region[i%len(region)], road[i%len(road)], 111+i, 1+i%9, 301+i%31)
	}
	mail := func(i int) string {
		return fmt.Sprintf("mailbox.%04d@relay%d.example.invalid", i, i%7)
	}
	tagged := func(i int) string {
		return fmt.Sprintf("Ops_Team+case-%03d@Mail.Example.invalid", i)
	}
	// 固定公开种子只用于构造无效演示串，绝不从系统或配置取凭据。
	digest := func(i int) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("synthetic-holdout-%d", i))))
	}
	key := func(i int) string { return "sk-" + "TEST" + digest(i)[:44] }
	bearer := func(i int) string { return "demo_" + digest(i)[:40] }
	password := func(i int) string { return "Toy!" + digest(i)[:12] + "7Z" }
	secret := func(i int) string { return "dummy_" + digest(i)[:32] }
	number := func(i int) string { return fmt.Sprintf("%05d", 40201+37*i) }
	epoch := func(i int) string { return fmt.Sprintf("%d", 1725739400123+293*i) }
	version := func(i int) string { return fmt.Sprintf("v%d.%d.%d-rc.%d", 1+i%5, i%13, i%23, i+1) }

	return []holdoutGroup{
		{"phone", holdoutMask, false, []holdoutFamily{
			f("conversation", phone, "赶不上车了，麻烦打§找我。", "把这个手机号§记进通讯录吧！", "改约下午，回电请拨§。"),
			f("bilingual", phone, "回电 / callback: §, after lunch.", "Please call § 确认取件时间。"),
			f("country", intl, "联系电话：§，工作日可接听。", "Call me at § before noon."),
			f("punctuation", dashed, "紧急联系人电话（§）已更新。", "Mobile: §, 短信优先。"),
			f("fullwidth", wide(phone), "手机号码是§。", "电话＝§，请周一联系。"),
			f("code", phone, `const mobile = "§"; send(mobile);`, "contact['phone'] = '§'\nreturn contact"),
			f("log", phone, "INFO contact.mobile=§ status=active", "[派单] phone: § | retry=false"),
		}},
		{"name", holdoutMask, false, []holdoutFamily{
			f("conversation", name, "我叫§，想换个取件时间。", "来访者是§，请帮忙开门。", "请让§下班后回我消息。"),
			f("bilingual", name, "Customer name: §, 申请延期。", "请把票寄给 § (primary contact)."),
			f("short", short, "本人姓名为§，已确认到场。", "预约人：§。到店自取。"),
			f("compound", compound, "联系人是§，麻烦转接。", "姓名：§，职务待补。"),
			f("punctuation", name, "收件人【§】，请核实。", "请找「§」登记。"),
			f("code", name, `const customerName = "§"; save(customerName);`, "profile['姓名'] = '§'\nprint(profile)"),
			f("log", name, "INFO 姓名=§ 操作=签收", "[入场] visitor_name=§ | checked=true"),
		}},
		{"address", holdoutMask, false, []holdoutFamily{
			f("conversation", address, "搬家后我住在§，周末可以来。", "帮我送到§就行，谢谢。", "请到§取文件。"),
			f("bilingual", address, "Ship to §, 收货前请先联系。", "新地址 / Address: § (office)."),
			f("punctuation", address, "快递地址是【§】，勿放门口。", "送达地点（§）已复核。"),
			f("fullwidth", wide(address), "住址：§。", "收货地址＝§，请修改。"),
			f("code", address, `let shippingAddress = "§"; submit();`, "payload['地址'] = '§'\nreturn payload"),
			f("log", address, "INFO delivery.address=§ | state=ready", "[登记] 住址: §；验证通过。"),
		}},
		{"email", holdoutMask, false, []holdoutFamily{
			f("conversation", mail, "资料请发到§，多谢！", "邮箱是§。周三查收。", "把§抄送上吧。"),
			f("bilingual", mail, "Please email § for 补件。", "转发给 § before Friday."),
			f("tagged", tagged, "联系邮箱：§，优先回复。", "Reply-To: §\n附件待补。"),
			f("punctuation", mail, "抄送《§》，尽快处理。", "Reply to <§> (team inbox)."),
			f("fullwidth", wide(mail), "电子邮箱是§，请确认。", "联系邮件：§。"),
			f("code", mail, `const email = "§"; queue(email);`, "params['mail'] = '§'\nreturn params"),
			f("log", mail, "INFO recipient=§ | queued=true", "[通知] email: §; result=ok"),
		}},
		{"negative", holdoutKeep, false, []holdoutFamily{
			f("conversation", number, "请把第§页的姓名栏留空，电话也不用填。", "请统计§条地址校验失败的记录。"),
			f("bilingual", version, "Release § 已完成，please review the notes.", "工单 § 的负责人仍未指定。"),
			f("fullwidth", wide(number), "剩余§份工单，周五归档。", "订单号＝§，无须回访。"),
			f("code", number, "const phoneNumber = null; // issue §", `if (!user.name) throw Error("MISSING_NAME_§");`),
			f("log", epoch, "INFO timestamp=§ elapsed_ms=47", "[worker] started_at=§ retries=0"),
			f("identifiers", number, "内存地址 0xAB§，请查看调用栈。", "邮箱组件 @ui/input-§ 已经升级。"),
			f("config", number, "API_KEY = os.getenv('API_KEY')  # task §", "password = None  # test §"),
			f("places", number, "上海市和北京市的图表共§行。", "南京市的道路规划报告有§字。"),
		}},
		{"credential", holdoutBlock, false, []holdoutFamily{
			f("key", key, "调试时密钥是§，请帮我看报错。", "OPENAI_API_KEY=§\nrun()"),
			f("bearer", bearer, "Authorization: Bearer §\nAccept: */*", `headers["Authorization"] = "Bearer §"`),
			f("password", password, "password=§&remember=false", `{"password":"§","enabled":true}`),
			f("chinese", password, "登录密码：§，请检查。", "临时密码是§。"),
			f("code", secret, `const client_secret = "§"; init();`, "api_key = '§'\nconnect()"),
			f("log", secret, "WARN access_token=§ status=expired", "DEBUG api_key: § | trace=on"),
		}},
		// 同一用户消息中的相邻 text 块，切分点落在标注内部，轮换首尾及中间位置。
		{"cross", holdoutProtect, true, []holdoutFamily{
			f("phone", phone, "请拨打§联系。", "Mobile: §, 请回电。"),
			f("name", name, "我叫§，来办理登记。", "联系人：§。"),
			f("address", address, "收货地址：§，仅工作日。", "我住在§。"),
			f("email", tagged, "请抄送§，谢谢。", "Email: §\n已确认。"),
		}},
		{"cross_credential", holdoutBlock, true, []holdoutFamily{
			f("key", key, "API key: §\n请检查格式。", "环境变量 OPENAI_API_KEY=§"),
			f("bearer", bearer, "Authorization: Bearer §\n", "header = 'Bearer §'"),
			f("password", password, "password=§\n", `{"password":"§"}`),
			f("secret", secret, "client_secret=§\n", "access_token=§&v=1"),
		}},
	}
}

type holdoutSample struct {
	before, value, after string
	parts                []string
}

func (f holdoutFamily) sample(i int, split bool) holdoutSample {
	frame := f.templates[i%len(f.templates)]
	before, after, ok := strings.Cut(frame, "§")
	value := f.value(i)
	if !ok || strings.Contains(after, "§") || value == "" {
		panic("invalid holdout annotation")
	}
	parts := []string{before + value + after}
	if split {
		r := []rune(value)
		k := []int{1, len(r) - 1, len(r) / 2, 1 + i%(len(r)-1)}[i%4]
		parts = []string{before + string(r[:k]), string(r[k:]) + after}
	}
	return holdoutSample{before, value, after, parts}
}

func (c holdoutSample) body() []byte {
	var content any = c.parts[0]
	if len(c.parts) > 1 {
		var chunks []map[string]string
		for _, p := range c.parts {
			chunks = append(chunks, map[string]string{"type": "text", "text": p})
		}
		content = chunks
	}
	b, err := json.Marshal(map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]any{{"role": "user", "content": content}},
	})
	if err != nil {
		panic("invalid holdout envelope")
	}
	return b
}

// 只接受原有信封和字段。直接检查转义后的 JSON 会漏掉 Unicode 转义和分块泄漏。
func holdoutOutbound(body []byte, count int) ([]string, bool) {
	var root map[string]any
	if json.Unmarshal(body, &root) != nil || len(root) != 2 || root["model"] != "gpt-4o-mini" {
		return nil, false
	}
	messages, ok := root["messages"].([]any)
	if !ok || len(messages) != 1 {
		return nil, false
	}
	m, ok := messages[0].(map[string]any)
	if !ok || len(m) != 2 || m["role"] != "user" {
		return nil, false
	}
	if count == 1 {
		v, ok := m["content"].(string)
		return []string{v}, ok
	}
	chunks, ok := m["content"].([]any)
	if !ok || len(chunks) != count {
		return nil, false
	}
	parts := make([]string, count)
	for i, chunk := range chunks {
		part, ok := chunk.(map[string]any)
		if !ok || len(part) != 2 || part["type"] != "text" {
			return nil, false
		}
		if parts[i], ok = part["text"].(string); !ok {
			return nil, false
		}
	}
	return parts, true
}

type holdoutStats struct {
	total, predictions, hits, changed        int
	boundary, fullLeak, partialLeak          int
	blocked, unavailable, unsupported, other int
	invalid, restore, retained, panics       int
}

func (s *holdoutStats) add(r holdoutStats) {
	s.total += r.total
	s.predictions += r.predictions
	s.hits += r.hits
	s.changed += r.changed
	s.boundary += r.boundary
	s.fullLeak += r.fullLeak
	s.partialLeak += r.partialLeak
	s.blocked += r.blocked
	s.unavailable += r.unavailable
	s.unsupported += r.unsupported
	s.other += r.other
	s.invalid += r.invalid
	s.restore += r.restore
	s.retained += r.retained
	s.panics += r.panics
}

// 这是公开的出站占位符格式。判定范围只使用 Restore 和构造时的标注。
var holdoutPlaceholder = regexp.MustCompile(`\{\{(?:EMAIL|PHONE|PERSON|ADDRESS|TERM)_[a-z2-7]{8}\}\}`)

func (s *holdoutStats) evaluate(engine *privacy.Engine, goal holdoutGoal, c holdoutSample) {
	s.total++
	defer func() {
		if recover() != nil {
			s.panics++
		}
	}()
	x, err := engine.Prepare("chat", c.body(), 17, 11)
	var probe string
	if x != nil {
		defer func() {
			x.Close()
			if x.Active() || x.Count() != 0 || x.Body != nil || x.Restore(probe) != probe {
				s.retained++
			}
		}()
	}
	if err != nil {
		switch {
		case errors.Is(err, privacy.ErrBlocked):
			s.blocked++
		case errors.Is(err, privacy.ErrUnavailable):
			s.unavailable++
		case errors.Is(err, privacy.ErrUnsupported):
			s.unsupported++
		default:
			s.other++
		}
		if x != nil && len(x.Body) != 0 {
			s.invalid++
		}
		if goal == holdoutKeep {
			s.changed++
		}
		return
	}
	if x == nil {
		s.invalid++
		return
	}
	parts, ok := holdoutOutbound(x.Body, len(c.parts))
	if !ok {
		s.invalid++
		return
	}
	if !slices.Equal(c.parts, parts) {
		s.changed++
	}
	input := strings.Join(c.parts, "")
	out := strings.Join(parts, "")
	matches := holdoutPlaceholder.FindAllStringIndex(out, -1)
	s.predictions += len(matches)
	lo, hi := len(c.before), len(c.before)+len(c.value)
	pos, covered := 0, 0
	found := false
	seen := make(map[string]bool)
	var rebuilt strings.Builder
	for _, m := range matches {
		rebuilt.WriteString(out[pos:m[0]])
		probe = out[m[0]:m[1]]
		value := x.Restore(probe)
		start := rebuilt.Len()
		rebuilt.WriteString(value)
		end := rebuilt.Len()
		if start == lo && end == hi && value == c.value {
			found = true
		}
		covered += max(0, min(hi, end)-max(lo, start))
		seen[probe] = true
		pos = m[1]
	}
	rebuilt.WriteString(out[pos:])
	if x.Count() != len(seen) || x.Active() != (len(seen) > 0) {
		s.invalid++
	}
	// 逐段恢复和整体恢复都要成功，避免把拆碎的占位符当作完整结果。
	var perPart strings.Builder
	for _, p := range parts {
		perPart.WriteString(x.Restore(p))
	}
	reversible := rebuilt.String() == input && x.Restore(out) == input && perPart.String() == input
	if !reversible {
		s.restore++
	}
	if goal == holdoutKeep {
		return
	}
	if found && reversible {
		s.hits++
	}
	if len(matches) > 0 && (!found || len(matches) != 1) {
		s.boundary++
	}
	// 整段原文仍在，或仅有一部分被占位符覆盖，都触发零泄漏门槛。
	// 多遮字、错拆成多个相邻占位符不计精确命中，即使没有明文泄漏。
	if strings.Contains(out, c.value) {
		s.fullLeak++
	} else if reversible && covered < len(c.value) {
		s.partialLeak++
	}
}

func (s holdoutStats) hardFailure(goal holdoutGoal) bool {
	if s.fullLeak+s.partialLeak+s.unavailable+s.unsupported+s.other+
		s.invalid+s.restore+s.retained+s.panics != 0 {
		return true
	}
	switch goal {
	case holdoutBlock:
		return s.blocked != s.total
	case holdoutProtect:
		return s.hits+s.blocked != s.total || s.predictions != s.hits
	}
	return false
}

// 按输入类别评分，避免把错分的占位符排除在分母外。
// 召回率的分母是该类别全部标注（含意外阻断）。不对家族百分比取平均。
func (s holdoutStats) passes(goal holdoutGoal) bool {
	if s.total == 0 || s.hardFailure(goal) {
		return false
	}
	switch goal {
	case holdoutMask:
		return s.predictions > 0 && 100*s.hits >= 95*s.predictions && 100*s.hits >= 95*s.total
	case holdoutKeep:
		return 100*s.changed <= s.total
	default:
		return true
	}
}

func (s holdoutStats) report(goal holdoutGoal) string {
	pct := func(n, d int) string {
		if d == 0 {
			return "NA"
		}
		return fmt.Sprintf("%.2f%%", 100*float64(n)/float64(d))
	}
	result := fmt.Sprintf("n=%d predictions=%d blocked=%d", s.total, s.predictions, s.blocked)
	switch goal {
	case holdoutMask, holdoutProtect:
		result += fmt.Sprintf(" exact=%d fp=%d missed=%d precision=%s recall=%s",
			s.hits, s.predictions-s.hits, s.total-s.hits, pct(s.hits, s.predictions), pct(s.hits, s.total))
	case holdoutKeep:
		result += fmt.Sprintf(" changed_or_blocked=%d change_rate=%s", s.changed, pct(s.changed, s.total))
	case holdoutBlock:
		result += fmt.Sprintf(" block_rate=%s", pct(s.blocked, s.total))
	}
	return result + fmt.Sprintf(" boundary=%d full_leak=%d partial_leak=%d invalid=%d restore_errors=%d retained=%d unavailable=%d unsupported=%d other_errors=%d panics=%d",
		s.boundary, s.fullLeak, s.partialLeak, s.invalid, s.restore, s.retained, s.unavailable, s.unsupported, s.other, s.panics)
}

func holdoutEngine() (engine *privacy.Engine) {
	defer func() {
		if recover() != nil {
			engine = nil
		}
	}()
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		return privacy.NewEngine(nil)
	}
	engine, err := privacy.NewGatewayEngine(dir, "")
	if err != nil {
		return nil
	}
	return engine
}

func TestPrivacyHoldout(t *testing.T) {
	if os.Getenv("PRIVACY_HOLDOUT") != "1" {
		t.Skip("set PRIVACY_HOLDOUT=1 to run the synthetic holdout")
	}
	engine := holdoutEngine()
	if engine == nil {
		t.Fatal("holdout engine initialization failed")
	}
	t.Logf("local_model=%t samples_per_family=%d", os.Getenv("ASTRLINK_TEST_DIR") != "", holdoutPerFamily)
	for gi, group := range holdoutFamilies() {
		t.Run(group.name, func(t *testing.T) {
			var total holdoutStats
			seen := make(map[string]bool)
			for fi, family := range group.families {
				t.Run(family.name, func(t *testing.T) {
					var stats holdoutStats
					for j := 0; j < holdoutPerFamily; j++ {
						// 子测试筛选不改变序号，单独重跑得到相同输入。
						c := family.sample((gi*16+fi)*holdoutPerFamily+j, group.split)
						id := strings.Join(c.parts, "")
						if seen[id] {
							t.Fatal("duplicate synthetic request")
						}
						seen[id] = true
						stats.evaluate(engine, group.goal, c)
					}
					total.add(stats)
					t.Log(stats.report(group.goal))
					// 家族只单独执行零容忍项，百分比门槛在类别汇总后判断。
					if stats.hardFailure(group.goal) {
						t.Fail()
					}
				})
			}
			if total.total == 0 {
				return // -run 排除了本类全部家族
			}
			t.Log(total.report(group.goal))
			if !total.passes(group.goal) {
				t.Error("holdout acceptance threshold missed")
			}
		})
	}
}

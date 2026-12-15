package privacy

import (
	"regexp"
	"strings"
)

var (
	formAction = regexp.MustCompile(`(?:邀请|添加|绑定|创建|注册|设置|登记|查询|选择)[\p{Han}]{0,6}$`)
	appAction  = regexp.MustCompile(`^(?:为什么|怎么|开发|界面|登录|提示|崩溃|报错|打不开|启动|显示|页面|版本)`)
	nameLabel  = regexp.MustCompile(`^(?:是|为|[:：])['"「“ \t]*\p{Han}{2,4}(?:$|[\s\p{P}])`)
)

// Both the upstream Chinese cue list and the offline model can cross word
// boundaries in technical prose. Check the adjacent characters at this
// occurrence, never exempt an entire string elsewhere in the request.
func nonPersonalPhrase(s string, start, end int) bool {
	before := s[max(0, start-60):start]
	after := s[end:min(len(s), end+54)]
	switch s[start:end] {
	case "段加长":
		return strings.HasSuffix(before, "字") && strings.HasPrefix(after, "度")
	case "时输入":
		return formAction.MatchString(before) && strings.ContainsAny(after, "@＠")
	case "全名":
		return nameLabel.MatchString(after)
	case "小", "小程", "小程序":
		// The tokenizer sometimes predicts only the first character.
		const app = "小程序"
		return strings.HasPrefix(s[start:], app) &&
			(start == 0 || strings.ContainsAny(before[max(0, len(before)-3):], "，。！？") || strings.HasSuffix(before, "这个")) &&
			appAction.MatchString(s[start+len(app):])
	}
	return false
}

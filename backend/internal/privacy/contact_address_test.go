package privacy

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChineseContactBoundaries(t *testing.T) {
	engine := NewEngine(nil)
	for _, tc := range []struct{ prefix, value, suffix string }{
		{"访客是", "赵知言", "，明天再来。"},
		{"麻烦让", "陆青", "下班时带走。"},
		{"请转告「", "欧阳云深", "」准时出发。"},
		{"寄给 ", "顾星月", "（加急）。"},
		{"来访人【", "吕岚", "】已签到。"},
		{`data["姓名"] = "`, "司马清和", `";`},
		{`const contactName = '`, "陈远岑", `';`},
		{"INFO guest_name=", "李知夏", " | ok"},
		{"Full name: ", "朱敏", ", paid."},
		{"入职后我住在", "杭州市西湖区星林巷６９号Ｂ座３单元２１１室", "，欢迎来玩。"},
		{"请把包裹寄往", "贵州省贵阳市云岩区风铃路15号院", "旁边。"},
		{"新住址是", "内蒙古自治区呼和浩特市新城区蓝溪街12号楼2门", "。"},
		{"地点为", "广东省云岚县溪木镇杏花村9组", "，请转告。"},
		{"快送到", "南京市鼓楼区自在路１２号２栋５０６室", "就好。"},
	} {
		text := tc.prefix + tc.value + tc.suffix
		body, err := json.Marshal(map[string]string{"model": "fixture", "input": text})
		require.NoError(t, err)
		x, err := engine.Prepare("responses", body, 1, 1)
		require.NoError(t, err)
		defer x.Close()
		wire := gjson.GetBytes(x.Body, "input").Str
		require.Equal(t, 1, x.Count(), "wrong occurrence count for %q", text)
		for token, original := range x.values {
			require.Equal(t, tc.value, original)
			require.Equal(t, tc.prefix+token+tc.suffix, wire)
		}
		require.Equal(t, text, x.Restore(wire))
	}
}

func TestChineseContactNonPersonalFields(t *testing.T) {
	for _, text := range []string{
		`const fileName = "宋青";`, `const applicationName = "吴明";`,
		"联系人：暂无。", "来访者是管理员。", "记录：文件名。", "请找「关键字」。",
		"请把报告寄给项目组。", "杭州市西湖区的道路规划图。", "浙江省杭州市的统计年鉴有12页。",
	} {
		body, err := json.Marshal(map[string]string{"model": "fixture", "input": text})
		require.NoError(t, err)
		x, err := NewEngine(nil).Prepare("responses", body, 1, 1)
		require.NoError(t, err)
		defer x.Close()
		require.Equal(t, text, gjson.GetBytes(x.Body, "input").Str)
	}
}

func TestTrimModelAddress(t *testing.T) {
	const street = "苏州市姑苏区月河路７号１幢３３０室"
	for _, tc := range []struct{ span, after, want string }{
		{"送到" + street, "请等候", street},
		{street + " (work", ").", street},
		{street + "（办公地址）", "已确认", street},
		{street + "附近", "碰头", street},
		{street + "附", "近集合", street},
		{street + "（东侧三楼）", "等候", street + "（东侧三楼）"},
		{street + " (Office 205", ")", street + " (Office 205"},
		{street + " (home", "land)", street + " (home"},
		{"松林村村口", "集合", "松林村村口"},
	} {
		const prefix = "地址："
		text := prefix + tc.span + tc.after
		require.Equal(t, tc.want, trimModelAddress(text, len(prefix), len(prefix)+len(tc.span)))
	}
}

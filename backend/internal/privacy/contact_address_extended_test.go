package privacy

import (
	"strings"
	"testing"
)

func TestChineseContactExtendedAddress(t *testing.T) {
	for _, tc := range []struct{ prefix, address, suffix string }{
		{"现在将住址改成了", "浅松省钟桥市润茗区白松路29号云栖公馆Ｃ座２单元６０１室", "，请更新。"},
		{"表里填的是", "沅川市瑞林区千灯街７８弄２５号１０８室", "。"},
		{"请寄往", "湖原省扬葵县钟亭乡溪鸣村5组37号", "即可。"},
		{"公寓位于", "雨峡市枫河区湖心星港12幢7层702室", "，谢谢。"},
		{"送到", "银台市槐南路31号2号楼8单元308室", "就行。"},
		{"住址为", "晴林市青浦区北辰胡同6号院2号楼7门", "。"},
		{"地址：", "榆柳市南湾区明溪路37号香竹花园5栋", "。"},
		{"目的地是", "绿岭自治区夏水市安芷区红杉路18号云熙雅舍5幢609室", "，别走错。"},
	} {
		got := streetValue(street.FindString(tc.prefix + tc.address + tc.suffix))
		if got != tc.address {
			t.Errorf("got %q, want %q", got, tc.address)
		}
	}
	for _, text := range []string{
		"星桥市石林区计划新建楼房15栋。",
		"浅松省钟桥市润茗区共新增公园12座。",
		"新林市民政部门今年发布了3号公告。",
		"请在地址字段校验楼栋和门牌号码是否少于12位。",
	} {
		if street.MatchString(text) {
			t.Errorf("unexpected address in %q", text)
		}
	}
}

func TestTrimModelAddressRowIndex(t *testing.T) {
	const home = "青台市清河区明和路11号2幢302室"
	for _, tc := range []struct {
		before, span, after string
		isIndex             bool
	}{
		{"行号,寄件地址,服务\r\n", "23,", home + ",普通", true},
		{"index,address\n", "37", "," + home, true},
		{"UPDATE parcels SET destination = '" + home + "' WHERE id = ", "92", ";", true},
		{"门牌,住址\n", "37", "," + home, false},
		{"序号,住址\n", "23", ",地址未填写", false},
		{"序号,住址\n", "23", "7," + home, false},
		{"UPDATE parcels SET destination = '" + home + "' WHERE unit = ", "92", ";", false},
		{"UPDATE parcels SET destination = 'unavailable' WHERE id = ", "92", ";", false},
		{"UPDATE parcels SET destination = '" + home + "' WHERE id = ", "92", "3;", false},
		{strings.TrimSuffix(home, "302室"), "302", "室，请按门铃。", false},
	} {
		text := tc.before + tc.span + tc.after
		want := tc.span
		if tc.isIndex {
			want = ""
		}
		if got := trimModelAddress(text, len(tc.before), len(tc.before)+len(tc.span)); got != want {
			t.Errorf("unexpected address boundary in %q: got %q, want %q", text, got, want)
		}
	}
}

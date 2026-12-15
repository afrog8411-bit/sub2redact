package privacy

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the complete outbound path, including overlapping rule hits and
// exact restoration of punctuation, SQL quoting and table delimiters.
func TestChineseContactLabeledNames(t *testing.T) {
	engine := NewEngine(nil)
	for _, tc := range []struct {
		input string
		names []string
	}{
		{"预约人姓名一栏填写的是「秦清和」，请确认。", []string{"秦清和"}},
		{"申请人输入框里显示的是“韩夏”。", []string{"韩夏"}},
		{"提单人写着『尹安然』，审批人为温青和。", []string{"尹安然", "温青和"}},
		{"接班人是周靖安，值班交给同事朱清和了。", []string{"周靖安", "朱清和"}},
		{"一位客户叫陆知遥，报销人填了司马川。", []string{"陆知遥", "司马川"}},
		{"材料由欧阳晓冬签字，经钱望舒复核。", []string{"欧阳晓冬", "钱望舒"}},
		{"明早跟司马明轩一起出发，与郑青共同出席。", []string{"司马明轩", "郑青"}},
		{"我和版本号一起提交了日志。", nil},
		{"备注\n署名：孟思远。", []string{"孟思远"}},
		{"const legalName = '夏明轩';", []string{"夏明轩"}},
		{"| 编号 | 姓名 | 班次 |\r\n| :- | :-: | -: |\r\n| 11 | 邓青 | 下午 |\r\n| 12 | 夏侯清和 | 夜间 |", []string{"邓青", "夏侯清和"}},
		{"\"编号\",\"员工姓名\",组别\n3,\"曹思远\",乙\n4,龚海,丙", []string{"曹思远", "龚海"}},
		{"备注,姓名\n\"门店,仓库\",汪雨晴", []string{"汪雨晴"}},
		{"批次\tfull_name\nA-1\t张晓岚", []string{"张晓岚"}},
		{"| 姓名 | 单号 |\n| --- | --- |\n| 江晚 | 12 |", []string{"江晚"}},
		{"insert into team (id, `姓名`, status) values (4, '吴青', 0), (8, '唐志远', 1);", []string{"吴青", "唐志远"}},
		{"INSERT INTO directory.people (legal_name) VALUES ('程月');", []string{"程月"}},
		{"INSERT INTO staff (notes, real_name) VALUES ('a,b', '褚晓云');", []string{"褚晓云"}},
		{"姓名,角色\n关数1,测试\n\n郑青,备注", nil},
		{"审批人：管理员。经程序处理。由系统确认。", nil},
		{"const fileName = '徐知遥'; const illegalName = '王航';", nil},
		{"公司全名为华联，文件全名为顾雨。", nil},
		{"文件名,内容\n梁晓丹,开发文档\nINSERT INTO products (name, code) VALUES ('吴雨', 2)", nil},
		{"INSERT INTO staff (姓名, 备注) VALUES ('--', '韩青');", nil},
		{"编号,姓名,部门\n李青,4,柳青", nil},
	} {
		body, err := json.Marshal(map[string]string{"model": "fixture", "input": tc.input})
		require.NoError(t, err)
		x, err := engine.Prepare("responses", body, 1, 1)
		require.NoError(t, err)
		wire := gjson.GetBytes(x.Body, "input").Str
		require.Equal(t, tc.input, x.Restore(wire))
		var names []string
		for _, value := range x.values {
			names = append(names, value)
		}
		require.ElementsMatch(t, tc.names, names, tc.input)
		x.Close()
	}
}

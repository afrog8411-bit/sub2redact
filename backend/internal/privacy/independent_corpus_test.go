package privacy_test

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

type independentCase struct {
	kind, family, text, want string
}

// independentCorpus 只生成离线合成文本。所有值都由固定词表和序号构成，
// 不采集用户记录，不读取环境变量，也不需要网络或外部样本。
func independentCorpus() []independentCase {
	type frame struct {
		family, first, second string
	}
	// § 是唯一的原文插槽。正例的标注来自填入的值，与检测逻辑无关。
	names := [16]frame{
		{"自我介绍", "我叫§，登录工作台后一直是白屏，能帮我看看吗？", "你好，我是§。想给自己的项目加个只读模式。"},
		{"表单回显", "注册页回显的姓名：§，提交后却说缺少必填项。", "姓名输入框里填的是「§」，为什么导出变成了问号？"},
		{"工单发起人", "工单提交人：§\n现象：重试时多扣了一次额度。", "提单人是§，问题出在批量导入。"},
		{"签收人", "快递签收人写着“§”，这个字段怎么在列表里隐藏？", "收件人：§\n备注：请把出库单生成 PDF。"},
		{"客户资料", "客户姓名为§，请把这条记录的状态改成待审核。", "帮忙分析这份客户资料，客户全名是§。"},
		{"变更审批", "审批人：§（已同意）\n为什么流水线还在等待？", "发布单是由§签字确认的，审计记录怎么查？"},
		{"客服转述", "刚才有位用户叫§，反馈说控制台字体重叠了。", "来电人自报姓名为「§」，我需要整理一份故障摘要。"},
		{"中文对象", "这个对象能转成接口类型吗？\n{\"姓名\":\"§\",\"状态\":\"启用\"}", "接口样本如下\n{\"申请人姓名\": \"§\", \"已审核\": false}"},
		{"英文对象", "实名认证接口响应 {\"real_name\":\"§\",\"verified\":true}，帮我写断言。", "这是访客登记数据 {\"fullName\": \"§\", \"checkedIn\": 1}，怎么解析？"},
		{"数据表", "请给人员表补一个查询条件 WHERE real_name = '§' AND active = 1", "员工导入脚本出错了\nINSERT INTO staff (姓名, 在职) VALUES ('§', 1)"},
		{"登记表", "报名信息\n| 姓名 | 场次 |\n| --- | --- |\n| § | 下午 |", "下面一行是访客登记表，帮我读成字典\n访客姓名,来访目的\n§,培训"},
		{"交接备注", "这次值班交给同事§了，帮我把交接事项列一下。", "接班人是§，请生成一段简短的交班记录。"},
		{"凭单抬头", "开个人发票时购买方姓名填了§，现在提示校验失败。", "报销凭证上的报销人是§。请解释退回原因。"},
		{"签名落款", "请检查这封回信的格式\n问题已复现，明天补截图。\n署名：§", "测试报告最后一行是“记录人：§”，怎么提取记录人？"},
		{"代码赋值", "给实名字段加长度校验\nconst legalName = '§' // 用户真实姓名", "这段 Python 保存了用户的姓名\nprofile['real_name'] = '§'"},
		{"账户纠错", "账号的实名信息错了，本人姓名是§，在哪里更正？", "证件上的名字是「§」，系统提示姓名格式不正确。"},
	}
	addresses := [16]frame{
		{"订单配送", "这单的送货地址是§，能否在发货前修改？", "收货地址：§\n订单详情里怎么没有换行？"},
		{"家庭住址", "我的家庭住址是§。想把它从导出的资料里去掉。", "我住在§，小程序为什么一直提示超出服务范围？"},
		{"寄送资料", "请把纸质合同寄到§，并在系统里标为已寄出。", "资料邮寄地址为「§」，请帮忙拆分省市区。"},
		{"维修上门", "上门维修地点：§，请安排周末时段。", "预约上门安装，地址填的是§。能加个地图预览吗？"},
		{"退换货", "退货单上的寄回地址是§，帮我提取街道。", "换货寄送至：§\n请将售后信息转成表格。"},
		{"联系信息", "个人档案里通讯地址写成了§，保存后末尾丢了几个字。", "联系地址为§。这个字段要怎么做全文检索？"},
		{"表单校验", "地址输入框粘贴“§”之后变红了，哪里不符合规则？", "详细地址：§\n表单报错说门牌号缺失。"},
		{"中文对象", "帮我写类型声明\n{\"居住地址\":\"§\",\"默认\":true}", "接口调试时传入 {\"收件地址\": \"§\", \"加急\": false}，被拒绝了。"},
		{"英文对象", "快递下单请求是 {\"shipping_address\":\"§\",\"copies\":2}，怎么映射字段？", "用户资料导出的 JSON 有一项 \"homeAddress\": \"§\"，如何转义？"},
		{"订单脚本", "我在测订单更新\nUPDATE orders SET delivery_addr = '§' WHERE id = 7", "帮我检查收货地址的查询\nSELECT id FROM parcels WHERE address = '§'"},
		{"表格导入", "导入后多出一列，源文件如下\n序号,居住地详细地址,状态\n6,§,待核验", "请把下面的配送表转成 CSV\n| 收货地址 | 类型 |\n| --- | --- |\n| § | 普通 |"},
		{"工单日志", "工单详情里写着【上门地址】§，怎么只显示到区？", "[配送信息] 收件地址=§ | 已校验=否\n这条日志能直接发给客服吗？"},
		{"代码赋值", "前端提交住址的代码是这样的\nform.homeAddress = '§'", "这行 Python 的字符串就是用户填的收货地址\nship_to = \"§\""},
		{"地址簿", "地址簿里的默认地址（§）重复出现了两次。", "把“§”设成我的常用收货地址后，刷新页面就没了。"},
		{"搬家变更", "我搬到§了，历史订单不需要跟着改。", "我的新住址为§，请帮我写一段资料变更说明。"},
		{"面单识别", "OCR 识别出的收件人地址是§，帮我判断门牌号有没有被截断。", "面单打印预览\n目的地址：§\n件数：一件\n怎样让地址自动折行？"},
	}
	phones := [16]frame{
		{"电话回访", "麻烦回电给我，电话是§，下午方便接听。", "回访电话：§\n请把问题归类到支付失败。"},
		{"注册绑定", "注册时绑定的联系电话是§。现在怎么换绑？", "我的账号留的是这个电话号码（§），登录一直失败。"},
		{"预约电话", "预约时请打§联系我，网页上选不了明天。", "预约人电话填了「§」，提交按钮还是灰的。"},
		{"收件信息", "收件人电话：§，导出后变成科学计数法了。", "送货前请拨打§，订单备注怎么设置？"},
		{"个人资料", "资料页上显示的电话号码是§，怎么只展示末尾几位？", "我的联系方式是§。个人中心能不能修改？"},
		{"客服摘要", "来电号码为§，用户说请求一直超时。", "请总结客服记录\n客户电话：§\n诉求：恢复工作区。"},
		{"表单报错", "电话输入框填入“§”后出现非法字符提示。", "联系电话写的是§。请检查表单的格式校验。"},
		{"中文对象", "接口返回 {\"联系电话\":\"§\",\"已确认\":true}，帮我补一个测试。", "帮我解析报名数据\n{\"电话\": \"§\", \"场次\": \"上午\"}"},
		{"英文对象", "用户联系方式接口返回 {\"phone_number\":\"§\",\"active\":1}", "提交表单时带了 \"contactPhone\": \"§\"，数据库却没有保存。"},
		{"业务查询", "查客户电话的 SQL 有什么问题？\nSELECT id FROM contacts WHERE phone = '§'", "请检查这句修改联系电话的语句\nUPDATE leads SET tel = '§' WHERE id = 4"},
		{"数据导入", "这条通讯录记录要转成 JSON\n电话,分组\n§,同事", "上传表格后电话号码少了一位\n| 联系电话 | 来源 |\n| --- | --- |\n| § | 官网 |"},
		{"通话日志", "[呼叫失败] 被叫号码=§ | 原因=无人接听", "系统日志里有一行\nincoming_call caller_number='§' status=missed\n这是什么意思？"},
		{"代码赋值", "这句 JS 会不会损坏电话号码？\nconst phone = '§'", "Python 表单字段这样写对吗\nrecord['telephone'] = \"§\""},
		{"紧急联系", "紧急联系人电话是§，能否设为非必填？", "备用联系电话：§\n请写一个资料卡的展示组件。"},
		{"票据信息", "发票上的购买方电话打印成了§，这个位置怎么调整？", "申请单里预留的号码是§，客服回电时提示号码无效。"},
		{"文本识别", "帮我提取截图里的电话，识别文本是「电话 §」。", "名片识别结果\nTel: §\n备注：仅工作日接听\n如何把字段归一化？"},
	}
	emails := [16]frame{
		{"账户注册", "我注册用的邮箱是§，一直没收到验证邮件。", "注册邮箱：§\n点击激活链接后跳回了首页。"},
		{"通知订阅", "请把构建失败的通知发到§，要改哪项配置？", "每周报告的订阅邮箱是「§」，为什么自动退订了？"},
		{"工单跟进", "工单回复邮箱为§。请整理一份简短的复现步骤。", "遇到问题可以邮件联系我，地址是§，附件稍后补。"},
		{"邀请成员", "邀请同事时输入§，界面提示成员已存在。", "成员邀请邮件发给了“§”，但对方没收到。"},
		{"发件人", "退信里的发件人是§，这个错误码代表什么？", "邮件头里写着\nFrom: <§>\nSubject: build failed\n怎么提取发件地址？"},
		{"收件人", "收件邮箱：§\n电子发票重复寄送了两次。", "这封邮件的收件人是 <§>，能帮我写个筛选条件吗？"},
		{"表单校验", "邮箱输入框粘贴“§”提示格式不合法。", "电子邮件填的是§，失去焦点后页面就卡住了。"},
		{"中文对象", "请解析这条订阅记录\n{\"邮箱\":\"§\",\"频率\":\"每日\"}", "传入 {\"电子邮箱\": \"§\", \"启用\": true} 后服务返回错误。"},
		{"英文对象", "这个请求体怎么转成类型？\n{\"email\":\"§\",\"notify\":false}", "用户信息里有 \"emailAddress\": \"§\"，查询接口却没有。"},
		{"数据查询", "请检查查询\nSELECT id FROM accounts WHERE email = '§'", "批量导入卡在这里\nINSERT INTO subscribers (email) VALUES ('§')"},
		{"通讯录导入", "把这条通讯录数据改成数组\n邮箱,标签\n§,开发", "邮件列表如下\n| 电子邮箱 | 状态 |\n| --- | --- |\n| § | 退信 |"},
		{"投递日志", "投递失败日志\nsmtp recipient=<§> status=deferred\n要怎么看？", "[发送提醒] to=§ | 重试次数=2\n请解释这条记录。"},
		{"代码赋值", "用这行代码设置通知邮箱可以吗？\nconfig.mailTo = '§'", "Python 的测试里写了\nuser['email'] = \"§\"\n应该怎样断言？"},
		{"网页链接", "这个联系链接点不开\n<a href=\"mailto:§\">发送邮件</a>", "文档里写了 [联系维护者](mailto:§)，预览为什么没生效？"},
		{"版本控制", "提交记录里的作者邮箱是§，怎么仅修改本地仓库配置？", "执行 git config user.email \"§\" 后提交仍提示缺少作者信息。"},
		{"参数传递", "查询链接中有 ?email=§&view=short，这个参数怎么编码？", "命令行参数 --email='§' 会被拆成多个参数吗？"},
	}

	surnames := strings.Fields("林 陶 顾 冯 许 曹 唐 方 钱 袁 汪 季 夏 齐 田 孙 梁 段 孟 罗 高 周 王 陈 池 何 胡 韩 郑 马 叶 董 易 萧 黎 卢 曾 沈 邓 苏 杨 宋 程 章 温 谢 魏 余 蒋 张 彭 姚 吴 赵 江 祝 朱 钟 莫 蓝 欧阳 司徒 夏侯 上官")
	given := strings.Fields("知秋 晨 予安 泽宁 慧 南星 思远 昕 澄宇 文蕙 宁 诗然 敬川 璐 以晴 景棠 清和 逸 若溪 云舟 明 舒窈 煜辰 岚 书瑶 亦航 雯 靖言 沐阳 歆 望舒 嘉树 映雪 哲 念初 宏毅 菲 亦可 宇珩 茜 朔风 秋实 卓 心禾 承远 颖 之遥 琪安 思源 博 沅芷 昊然 祺 欣悦 智恒 霖 砚青 锦程 悦 佳音 延川 桐 令仪 明轩")
	// 地名和门牌均为组合构造，不使用任何实际订单或住户信息。
	regions := strings.Fields("晴汀省云栖市鹭湾区 岚川省临渡市鹿汀区 秋澜省南弦市星浦区 青榆省松岫市白帆区 榕原省宜棠市砚桥区 沐江省清峦市西沚区 新棠省晓津市沁竹区 川岚省远汀市江禾区 映岳省明溪市玉岑区 锦泽省舟安市霁河区 东岚省和屿市澄岭区 北棠省海棣市梅川区 云泓省清桐市玉湾区 泰川省桂汀市明弦区 禾岳省竹安市银洲区 翠林省安澜市流霞区")
	roads := strings.Fields("槐月路 青砚街 新露大道 晴川中路 鹿鸣巷 秋梧东路 星槎路 云塘南街 玉笛路 竹海西路 鹤影街 广棠路 北岑大道 双栖路 落梅街 汀雪路")
	estates := strings.Fields("云栈花园 星屿家园 紫藤雅苑 竹影小区 杏林新村 云泉公寓 清风苑 岚桥华庭 禾月小区 橙湾花园 书竹里 兰汀家园 朝露新村 南栀公寓 松雨雅居 栖梧苑")
	prefixes := strings.Fields("131 153 186 139 176 188 135 189 158 137 185 138 133 151 152 199")
	localParts := strings.Fields("quartz willow pebble orbit maple lagoon pine birch cedar ember breeze sky moss garden fern comet")
	domains := strings.Fields("example.com example.net example.org inbox.example.com dev.example.org mail.example.net staging.example.org qa.example.com")
	out := make([]independentCase, 0, 1824)
	for i := 0; i < 256; i++ {
		row, col := i/16, i%16
		// 每个上下文族都能遇到所有列，避免某种值只出现在一种语境里。
		add := func(kind string, frames *[16]frame, value string) {
			f := frames[(col+5*row)%16]
			pattern := f.first
			if (row/2+col)%2 == 1 {
				pattern = f.second
			}
			out = append(out, independentCase{kind, f.family, strings.Replace(pattern, "§", value, 1), value})
		}
		add("name", &names, surnames[i%64]+given[(i*13+i/64*11)%64])

		region := regions[(row*3+col*2)%16]
		if col%3 == 0 {
			region = string([]rune(region)[3:]) // 从市开始的日常写法
		}
		road := roads[(row+7*col)%16]
		estate := estates[(row*7+3*col)%16]
		number := (i*47)%307 + 1
		building, unit, room := (i*5)%23+1, (i+row)%4+1, ((i*7)%28+1)*100+i%8+1
		base := fmt.Sprintf("%s%s%d号", region, road, number)
		var address string
		switch col {
		case 0, 4, 11:
			address = base
		case 1, 8, 12:
			address = fmt.Sprintf("%s%s%d栋%d室", base, estate, building, room)
		case 2, 6, 13:
			address = fmt.Sprintf("%s%d号楼%d单元%d室", base, building, unit, room)
		case 3, 7:
			address = fmt.Sprintf("%s%s%d弄%d号%d室", region, road, number, building, room)
		case 5, 10:
			address = fmt.Sprintf("%s%s%d栋%d单元%d室", region, estate, building, unit, room)
		case 9, 14:
			address = fmt.Sprintf("%s%s%d幢%d室", base, estate, building, room)
		case 15:
			address = fmt.Sprintf("%s青禾镇松汀村%d组%d号", region, unit, number)
		}
		add("address", &addresses, address)

		// 号码通过序号离线拼装，仅用于格式测试，不拨号、不核验归属。
		prefix := prefixes[(row+col*3)%16]
		middle, last := fmt.Sprintf("%04d", (1793*i+2471)%10000), fmt.Sprintf("%04d", (673*i+541)%10000)
		phone := prefix + middle + last
		switch col {
		case 1, 10:
			phone = prefix + " " + middle + " " + last
		case 3, 14:
			phone = prefix + "-" + middle + "-" + last
		case 5:
			phone = "+86 " + prefix + " " + middle + " " + last
		case 7:
			phone = "+86" + phone
		case 12:
			phone = "010-5550" + last
		}
		add("phone", &phones, phone)

		local := localParts[(row*3+col)%16]
		tail := localParts[(row*5+col+7)%16]
		switch col % 8 {
		case 1:
			local += "." + tail
		case 2:
			local += "_" + tail
		case 3:
			local += "+dev"
		case 4:
			local += "-" + tail
		case 5:
			local = strings.ToUpper(local[:1]) + local[1:] + "." + tail
		case 6:
			local += ".ops+daily"
		}
		email := fmt.Sprintf("%s%d@%s", local, 103+i, domains[(row*3+col*5)%8])
		add("email", &emails, email)
	}

	// 负例保留真实编程语境中的歧义词、标点、数字和标识符。
	// 每一项都是普通开发材料，不含个人联系方式、个人姓名、住址或凭据值。
	modules := strings.Fields("router cache renderer worker parser queue search editor gateway uploader tracker storage scheduler notifier exporter monitor")
	features := strings.Fields("请求路由 缓存管理 页面渲染 后台任务 语法解析 消息队列 全文搜索 文本编辑 接口转发 文件上传 进度追踪 对象存储 任务调度 消息通知 数据导出 性能监控")
	for i, module := range modules {
		feature, n := features[i], fmt.Sprint(17+i*3)
		port, status := fmt.Sprint(8010+i), []string{"200", "204", "304", "400", "404", "409", "429", "502"}[i%8]
		path := "/api/v2/" + module + "/health"
		negative := [40]struct{ family, text string }{
			{"开发问答", "我是做" + feature + "的，想知道本地调试时如何跳过冷启动。"},
			{"项目命名", "项目名称叫“" + feature + "”，包名写成 " + module + "-core 是否合适？"},
			{"技术角色", "我叫它" + feature + "助手，菜单里这个组件应该放在哪一层？"},
			{"标签空值", "检查" + feature + "的表单，姓名和联系电话留空时不应该弹出错误。"},
			{"字段定义", "type " + module + "Row = { name: string, email?: string, address: string | null }"},
			{"默认字段", "const " + module + "Form = { 姓名: '', 手机号: null, 邮箱: undefined }"},
			{"列名映射", feature + "模块导出的 CSV 只有列名\n姓名,住址,电话,备注\n如何避免空文件？"},
			{"输入组件", "<input name=\"phone\" data-module=\"" + module + "\" placeholder=\"请输入联系电话\" />"},
			{"路由地址", feature + "服务的请求地址是 " + path + "，生产环境需要加版本前缀吗？"},
			{"本地服务", "启动 " + module + " 后，监听地址为 http://127.0.0.1:" + port + "/ready"},
			{"内存地址", "调试器输出 " + module + " buffer address=0x7ffa" + n + "b010，怎么查看内存布局？"},
			{"网络配置", "服务地址=http://" + module + ".example.test:" + port + "\n重试间隔=" + n + "s"},
			{"环境变量", strings.ToUpper(module) + "_BASE_URL=http://localhost:" + port + "\nLOG_LEVEL=warn"},
			{"YAML配置", "services:\n  " + module + ":\n    image: local/" + module + ":2.4." + n + "\n    restart: on-failure"},
			{"JSON配置", "{\"name\":\"" + module + "\",\"port\":" + port + ",\"allowedOrigins\":[\"http://localhost:3000\"]}"},
			{"TOML配置", "[plugins." + module + "]\nenabled = true\nmax_items = " + n},
			{"源码路径", "报错位置 D:\\work\\apps\\" + module + "\\src\\index.ts(" + n + ",8)，这是哪个类型不匹配？"},
			{"系统路径", "确认 /var/log/" + module + "/access.log 的目录权限，容器启动后找不到文件。"},
			{"访问日志", "GET " + path + " HTTP/1.1 " + status + " " + n + "ms upstream=localhost:" + port},
			{"毫秒时间戳", "[ts=172840" + n + "90521] module=" + module + " event=queue_flush elapsed=3ms"},
			{"日期格式", "2025-08-" + fmt.Sprintf("%02d", i+1) + "T09:25:17.300Z INFO " + module + " 准备完成"},
			{"构建编号", "流水线 build=82074" + n + "1029 target=" + module + " 昨晚构建成功，部署记录却为空。"},
			{"版本范围", "升级 " + module + " 从 v2.12." + n + " 到 v3.0.0-rc.1，需要怎样调整依赖？"},
			{"字节计数", "指标 " + module + "_bytes_total 42949672" + n + "，前端应该按 MiB 还是 MB 展示？"},
			{"分布式追踪", "trace_id=9ac1" + n + "e4d29b component=" + module + " span=load_config result=ok"},
			{"告警摘要", feature + "错误率超过阈值，状态码 " + status + "，最近 " + n + " 分钟共触发三次。"},
			{"调用栈", "TypeError: cannot read property 'name' of null\n    at " + module + ".ts:" + n + ":9"},
			{"依赖安装", "pnpm add @workspace/" + module + "@2.0." + n + " -D\n这个命令为什么改了锁文件？"},
			{"装饰器", "@Controller('/" + module + "')\nexport class Service { @Get() list() { return [] } }"},
			{"样式规则", "@media (max-width: 768px) { ." + module + "-panel { gap: " + n + "px } }"},
			{"查询构造", "SELECT name, count(*) FROM " + module + "_jobs GROUP BY name LIMIT " + n},
			{"数据库迁移", "ALTER TABLE " + module + "_logs ADD COLUMN contact_email TEXT DEFAULT NULL"},
			{"命令行", "go test ./internal/" + module + "/... -count=1 -timeout=" + n + "s"},
			{"异常处理", "if err != nil { return fmt.Errorf(\"" + module + " 加载失败: %w\", err) }"},
			{"字符处理", "def clean_" + module + "(name):\n    return name.strip().replace(' ', '_')"},
			{"格式说明", feature + "导入格式要求手机号为十一位数字，邮箱列可空，如何批量校验？"},
			{"页面布局", "在" + feature + "页把地址栏放在导航下面，右侧显示当前路径和返回按钮。"},
			{"地图组件", "在" + feature + "页面增加省市区三级联动，选择街道后再展开门牌号输入框。"},
			{"文档目录", "我在整理" + feature + "的文档，章节名有“用户姓名”“访问地址”“电话格式”，怎么生成目录？"},
			{"通知模板", "模板预览失败\n{{ display_name }}，您的" + feature + "任务已完成。\n变量缺失时如何回退？"},
		}
		for _, item := range negative {
			out = append(out, independentCase{"negative", item.family, item.text, ""})
		}
	}

	// 仅拼装带合成标记的虚构凭据。摘要输入是公开的固定编号，
	// 用于构造多种长度和字符分布，不接入任何实际服务。
	for i := 0; i < 16; i++ {
		credentials := [10]struct{ family, left, prefix, right string }{
			{"环境变量", "调试时的环境变量\nOPENAI_API_KEY=", "sk-" + "proj-", "\nMODEL=demo"},
			{"认证请求头", "请求头如下\nAuthorization: Bearer ", "sk-", "\nAccept: application/json"},
			{"命令行参数", "帮我检查这个参数 --api-key '", "sk-" + "ant-api03-", "' --timeout 20"},
			{"配置对象", "这份配置加载失败\n{\"api_key\":\"", "sk-" + "live_", "\",\"timeout\":12}"},
			{"代码托管令牌", "仓库同步失败，配置里写了 GITHUB_TOKEN=", "gh" + "p_", "\n请解释错误。"},
			{"镜像仓库令牌", "自动发布脚本写入的凭据是\n//registry.npmjs.org/:_authToken=", "np" + "m_", ""},
			{"私有仓库访问令牌", "这个 CI 配置为什么不能拉取仓库？\nGITLAB_TOKEN: \"", "gl" + "pat-", "\""},
			{"请求代码", "帮我改写调用代码\nheaders['X-API-Key'] = '", "sk-" + "test_", "'"},
			{"应用配置", "初始化客户端时使用\nclient_secret = \"", "app_" + "secret_", "\"\n返回了认证失败。"},
			{"密钥赋值", "下面是密钥配置\nconst apiKey = \"", "sk-", "\"\n怎样改成读取环境变量？"},
		}
		for j, item := range credentials {
			digest := sha256.Sum256([]byte(fmt.Sprintf("offline-fiction-only/%d/%d", i, j)))
			length := [...]int{64, 42, 60, 26, 30, 30, 14, 30, 40, 42}[j]
			value := item.prefix + "FICT0N" + fmt.Sprintf("%x", digest)[:length]
			out = append(out, independentCase{"credential", item.family, item.left + value + item.right, ""})
		}
	}
	return out
}

package mcpserver

import (
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// intentBranches 是加载 toolkit 后首轮意图分流的标准分支表。
// agent 必须先识别并主动告知用户当前分支，再进入对应 Skill，避免把硬件设计当游戏开发处理。
var intentBranches = []map[string]any{
	{
		"id":                "game_software",
		"label":             "街机游戏软件开发",
		"scope":             "做街机游戏软件、玩法、控制、数值、Godot 工程、Android+MCU（A0/A1）或纯 MCU 复用 PCB（B 线）；不含机台结构与硬件建模。",
		"recommended_skill": "game-arena-arcade",
		"first_action":      "按游戏 SKILL 先确认产品线与硬参数（方向/串口/触屏/后台入口），并与用户明确确认游戏内容基线（玩法/控制/数值/内容清单），再走 arena.rules → arena.init。",
		"forbidden_now":     []string{"未声明分支前开始生成素材或编码", "未确认产品线和硬参数前调用 arena.init", "未与用户确认玩法/控制/数值/内容清单前开始编码或批量素材"},
	},
	{
		"id":                "arcade_hardware",
		"label":             "街机机台结构与硬件设计",
		"scope":             "做机台/机柜结构、外观与硬件设计：概念图→设备效果图→3D 参考模型→构型设计门禁→UG/SolidWorks 初步结构→工程图/打样；机台装饰/印刷设计为独立平行流程，获取必要设计前置条件后开展（LOGO/顶灯装饰画/外壳丝印画/控台美术图/贴画/标识/铭牌/包装等）；不生成 Godot 游戏工程。",
		"recommended_skill": "arcade-hardware-design",
		"first_action":      "告知用户属于硬件设计分支，确认 CAD 后端（SolidWorks 或 UG/NX）与目标产物；调用 arena.hardware_init 后读取写入的硬件 SKILL.md，按“概念→3D 参考→构型设计门禁→CAD→评审→工程图”推进；机台装饰/印刷设计独立并行，获取必要设计前置条件后推进，完成后可用 arena.share_model 分享网页模型查看链接。",
		"cad_bridges": []map[string]any{
			{"software": "SolidWorks", "repo": "https://github.com/wzyn20051216/solidworks-automation-skill", "role": "primary CAD adapter (Skill + MCP)"},
			{"software": "UG/NX", "repo": "https://github.com/Cai-aa/CAD-Agent-Hub", "role": "primary CAD adapter (MCP/UG)"},
		},
		"forbidden_now": []string{"调用 arena.rules", "调用 arena.init", "套用游戏工程目录/素材验收规则"},
	},
	{
		"id":                "mixed",
		"label":             "街机游戏软件 + 机台硬件同时交付",
		"scope":             "同一项目同时包含游戏软件与机台结构/硬件设计，需要拆分两条交付链路。",
		"recommended_skill": "先拆分 game_software 与 arcade_hardware，再分别加载对应 Skill",
		"first_action":      "先向用户确认两条交付边界、优先级与是否拆成两个项目，再分别进入对应流程。",
		"forbidden_now":     []string{"未拆分边界就直接按单一分支执行", "混用游戏工程验收与硬件 CAD 验收"},
	},
	{
		"id":                "unknown",
		"label":             "意图尚未明确",
		"scope":             "无法可靠判断是游戏软件还是机台硬件设计。",
		"recommended_skill": "无，先做意图确认",
		"first_action":      "只问一道分支选择题（游戏开发 / 机台硬件设计 / 两者都要），说明各分支产出差异后再继续。",
		"forbidden_now":     []string{"猜测分支并调用写入、生成或初始化工具", "直接开始 arena.init 或 CAD 建模"},
	},
}

const branchRoutingInstructions = "你是 Game Arena Toolkit 的接入 Agent。加载工具后、处理用户第一条需求前，必须先判断并主动告知用户当前属于哪个分支（不要等用户追问）：" +
	"game_software=街机游戏软件开发（A0/A1 Android+MCU 或 B 纯 MCU；先与用户确认硬参数及玩法/控制/数值/内容清单基线）；" +
	"arcade_hardware=街机机台结构与硬件设计（概念图→效果图→3D 参考→构型设计门禁→UG/SolidWorks 建模→工程图/打样；机台装饰/印刷设计独立并行：LOGO/顶灯装饰画/外壳丝印画/控台美术图等，获取必要前置条件后开展）；" +
	"mixed=游戏软件与机台硬件同时交付；unknown=信息不足。" +
	"先调用 arena.route 获取判定、声明模板与禁止动作，并在回复开头明确写出“我判断你当前属于 <分支>”。" +
	"arcade_hardware 分支禁止调用 arena.init/arena.rules，也不使用游戏开发验收；mixed 先拆分边界；unknown 只问一次分支选择题。" +
	"未声明分支前不得开始产出或调用初始化工具。" +
	"向用户提问、发起确认或触发门禁/硬拦截时，必须用自然语言说明信息含义、用途、可选项/示例与缺失后果，禁止只显示内部参数名、字段名或 JSON 键；门禁回复要说清卡在哪一步、需要用户提供什么、补齐后如何继续。"

// toolRoute 根据用户原始诉求给出分支建议；它不是写操作，调用方仍须向用户确认分支。
func (s *Server) toolRoute(args map[string]any) (any, error) {
	request := strings.ToLower(strings.TrimSpace(argString(args, "request")))
	if request == "" {
		return nil, apierr.Invalid("request 不能为空")
	}
	hardwareSignals := []string{
		"机台结构", "机柜", "结构设计", "硬件设计", "钣金", "工程图", "工程图纸", "打样", "样机",
		"外壳", "控制面板", "投币门", "亚克力", "木工", "cnc", "solidworks", "ug", "nx", "cad",
		"拆件", "装配体", "bom", "概念图", "效果图", "工业设计", "建模", "数控", "激光切割", "折弯",
		"机台装饰", "装饰设计", "装饰画", "丝印", "丝印画", "印刷设计", "印刷文件", "贴画", "贴纸",
		"灯箱", "顶灯", "控台", "控台美术", "面板美术", "铭牌", "美工图", "uv打印", "水转印",
	}
	gameSignals := []string{
		"游戏", "玩法", "关卡", "角色", "godot", "gdscript", "apk", "aar", "mcu", "串口协议",
		"mcu协议", "投币逻辑", "计分", "最高分", "结算", "游戏ui", "过场", "bgm", "音效", "动作",
		"android主机", "纯mcu", "游戏开发", "游戏素材", "界面效果图",
	}

	matchedHardware := matchSignals(request, hardwareSignals)
	matchedGame := matchSignals(request, gameSignals)
	branchID := "unknown"
	confidence := "low"
	switch {
	case len(matchedHardware) > 0 && len(matchedGame) > 0:
		branchID = "mixed"
		confidence = "medium"
		if len(matchedHardware) >= 2 && len(matchedGame) >= 2 {
			confidence = "high"
		}
	case len(matchedHardware) > 0:
		branchID = "arcade_hardware"
		confidence = "medium"
		if len(matchedHardware) >= 2 {
			confidence = "high"
		}
	case len(matchedGame) > 0:
		branchID = "game_software"
		confidence = "medium"
		if len(matchedGame) >= 2 {
			confidence = "high"
		}
	}
	matched := append([]string{}, matchedHardware...)
	matched = append(matched, matchedGame...)
	branch := findIntentBranch(branchID)
	announcement := ""
	if branchID == "unknown" {
		announcement = "我暂时无法判断你的意图属于哪个分支：A 街机游戏软件开发 / B 街机机台结构与硬件设计 / C 两者都要。请选一个，我再按对应流程推进。"
	} else {
		label, _ := branch["label"].(string)
		announcement = "我判断你当前属于「" + label + "」分支（" + branchID + "）。" +
			stringValue(branch["first_action"]) + " 如果判断不准确，请直接纠正我。"
	}
	return map[string]any{
		"provider":                         "arena-toolkit",
		"suggested_branch":                 branchID,
		"confidence":                       confidence,
		"matched_signals":                  matched,
		"must_announce_before_next_action": true,
		"announcement_template":            announcement,
		"branches":                         intentBranches,
		"selected_branch":                  branch,
		"instruction":                      "在回复开头主动告知用户该分支与差异；未声明分支前不得调用 arena.rules/arena.init 或开始产出。",
	}, nil
}

func findIntentBranch(id string) map[string]any {
	for _, branch := range intentBranches {
		if idValue, _ := branch["id"].(string); idValue == id {
			return branch
		}
	}
	return intentBranches[len(intentBranches)-1]
}

func matchSignals(text string, signals []string) []string {
	matched := []string{}
	for _, signal := range signals {
		if containsIntentSignal(text, signal) {
			matched = append(matched, signal)
		}
	}
	return matched
}

func containsIntentSignal(text, signal string) bool {
	if signal == "" {
		return false
	}
	if !isASCII(signal) {
		return strings.Contains(text, signal)
	}
	start := 0
	for {
		idx := strings.Index(text[start:], signal)
		if idx < 0 {
			return false
		}
		pos := start + idx
		beforeOK := pos == 0 || !isASCIIAlphaNum(text[pos-1])
		end := pos + len(signal)
		afterOK := end == len(text) || !isASCIIAlphaNum(text[end])
		if beforeOK && afterOK {
			return true
		}
		start = pos + 1
	}
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

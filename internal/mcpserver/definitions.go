package mcpserver

// toolDefinitions 返回 MCP tools/list 定义（schema v1 §2 冻结工具面）。
func toolDefinitions() []map[string]any {
	obj := func(props map[string]any, required ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	str := map[string]any{"type": "string"}
	strList := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	projectRoot := map[string]any{"type": "string", "description": "本地工程根目录（缺省为 MCP Server 工作目录）"}
	projectID := map[string]any{"type": "string", "description": "云端项目 id（缺省取 .game-arena/sync-state.json）"}

	return []map[string]any{
		{
			"name":        "arena.route",
			"description": "加载 toolkit 后处理用户第一条需求时先调用：判断并主动告知用户当前意图分支（game_software=街机游戏软件开发；arcade_hardware=街机机台结构与硬件设计；mixed=两者同时；unknown=信息不足）。返回建议分支、命中信号、必须使用的分支声明模板、分支 Skill 与禁止动作；未声明分支前不得调用 arena.rules/arena.init 或开始产出。",
			"inputSchema": obj(map[string]any{
				"request": map[string]any{"type": "string", "description": "用户原始需求原文"},
			}, "request"),
		},
		{
			"name":        "arena.hardware_init",
			"description": "硬件设计分支专用：云端登记 hardware 类型项目（不走 arena.init / Godot 脚手架），写入硬件设计 SKILL.md（含机台装饰/印刷设计流程）、初始 .game-arena/spec.json 与 sync-state。规格确认后用 arena.spec_push 同步，云端项目/规格/分享可复用同一登记面。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "name": str, "project_id": str,
			}),
		},
		{
			"name":        "arena.share_model",
			"description": "将本地构建好的 .glb 模型与离线 WebGL 查看页打成分享包，复用分享预签名直传链路，登记 kind=model；返回 share_url 供同事在网页内旋转/缩放查看模型（需已登记项目并同步已确认规格；仅分享 GLB，不上传原生 CAD）。随后用机台概念/效果图生成竖版推广海报（写入模型查看二维码与街机工坊信息），保存至 OSS 并绑定分享；图片生成消耗账号积分一次，后续控制台复用 poster_asset_id 不再计费（额外需 assets:generate 作用域）。海报失败时带出 poster_error 不阻断分享。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "project_id": projectID,
				"model_path":   map[string]any{"type": "string", "description": "本地 .glb 文件路径（相对工程根或绝对路径）"},
				"title":        map[string]any{"type": "string", "description": "查看页标题，缺省取模型文件名"},
				"spec_version": map[string]any{"type": "integer", "description": "缺省取 sync-state 当前规格版本"},
			}, "model_path"),
		},
		{
			"name":        "arena.rules",
			"description": "拉取平台规则束（模板/槽位/范围/角色/验收派生）并写入本地 24 小时缓存。先拉规则再填规格。",
			"inputSchema": obj(map[string]any{"refresh": map[string]any{"type": "boolean"}, "project_root": projectRoot}),
		},
		{
			"name":        "arena.init",
			"description": "初始化本地 Godot 工程脚手架（规范文件、骨架、导出预设、git），并登记云端项目取 project_id（离线时本地先行）。仅适用于 A线（Android+MCU）；B线（纯 MCU 复用 PCB）不走本工具。orientation/串口端口波特率/触屏三项为硬参数，须先与用户确认再传入（模板推断不替代确认）：orientation 落盘为 project.godot [display] 与 Android 方向锁，未传入回退横屏并告警；serial_port/serial_baud_rate 落盘为 scripts/serial_config.json，未传入按默认兜底并告警，不得当真机交付值；touchscreen=触屏时禁止 backend_entry=5click，未传入按非触屏兜底并告警。product_type=pure_mcu 直接拒绝并指引附录 A。",
			"inputSchema": obj(map[string]any{
				"project_id": projectID, "name": str, "template": str, "project_root": projectRoot,
				"orientation":      map[string]any{"type": "string", "enum": []string{"landscape", "portrait", "横屏", "竖屏"}, "description": "屏幕方向硬参数：横屏或竖屏，须先与用户确认"},
				"product_type":     map[string]any{"type": "string", "enum": []string{"android_mcu", "pure_mcu"}, "description": "产品线硬参数：A线 android_mcu 或 B线 pure_mcu；B线不走 arena.init，缺省 A线"},
				"serial_port":      map[string]any{"type": "string", "description": "串口端口硬参数：真实硬件端口（如 ttyS0/ttyUSB0），须先与用户确认；未传入按 ttyS0 兜底并告警"},
				"serial_baud_rate": map[string]any{"type": "integer", "description": "串口波特率硬参数：真实硬件波特率（如 9600/57600/115200），须先与用户确认；未传入按 115200 兜底并告警"},
				"touchscreen":      map[string]any{"type": "string", "enum": []string{"touch", "non_touch", "触屏", "非触屏"}, "description": "触屏硬参数：touch 或 non_touch，须先与用户确认；触屏时禁止用连续点击5次入口"},
				"backend_entry":    map[string]any{"type": "string", "enum": []string{"5click", "long_press_pin", "physical_combo", "mcu_button", "menu_combo"}, "description": "后台入口硬参数：触屏时必填 5click 以外的项（长按+PIN/物理键组合/MCU按钮/菜单连击）"},
				"local_serial":     map[string]any{"type": "boolean"}, "cloud_tunnel": map[string]any{"type": "boolean"},
			}),
		},
		{
			"name":        "arena.spec_get",
			"description": "拉取云端已确认规格书落盘 .game-arena/spec.json。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.spec_push",
			"description": "推送本地 spec.json 同步上云（哈希乐观并发，冲突返回云端版本/哈希）。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.resources_derive",
			"description": "按已确认规格与规则束在本地派生资源表基线并落盘（离线可用，吃 24h 规则缓存）。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.resources_get",
			"description": "拉取云端资源表落盘 .game-arena/resources.json。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.resources_push",
			"description": "推送本地 resources.json（按 role upsert，哈希并发）。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.assets_models",
			"description": "查询某能力当前可用的模型类型（只返回类型标签，如 3D 的高模/高模极速版/低模，不暴露具体模型名；每个标签唯一对应一个平台模型）。用户需要选择模型类型时：先调用本工具拿到可用类型，再用选择题让用户选；选定的 model_type 传入 arena.assets_generate。items 为空表示平台自动选择模型，无需询问；不要向用户展示或自行编造具体模型名。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot,
				"capability":   map[string]any{"type": "string", "enum": []string{"text_to_image", "image_to_image", "text_to_video", "image_to_animation", "animation_to_sprite", "image_to_model", "image_cutout", "text_to_music", "text_to_speech"}},
			}, "capability"),
		},
		{
			"name":        "arena.assets_generate",
			"description": "通道 A 云生成素材。资产平台共 9 项能力：text_to_image/image_to_image（生图）、text_to_video/image_to_animation（生视频）、animation_to_sprite（视频转 sprite，平台处理不扣 tokens）、image_to_model（3D 模型）、image_cutout（抠图，平台处理不扣 tokens）、text_to_music（BGM）、text_to_speech（语音）。存在多种可用模型类型时，先调用 arena.assets_models 获取类型并让用户选择，再把选定值作为 model_type 传入（不要传具体模型名/provider）。⭐角色动作标准链路：角色图 --image_to_animation→ 动作视频 --animation_to_sprite→ sprite 序列，每个动作（待机/行走/攻击/受击）各走一遍，只生成静态图不算完成动作；特效同理（text_to_video→animation_to_sprite）。提示词须满足风格一致性三要素：用户定义风格、游戏视角、场景特定要求（见 SKILL §2）；后处理输入资产须先经 arena.assets_upload 上传拿到 asset_id。长任务：立即返回 job_id，用 arena.jobs_status 轮询。",
			"inputSchema": obj(map[string]any{
				"project_id": projectID, "project_root": projectRoot, "capability": map[string]any{"type": "string", "enum": []string{"text_to_image", "image_to_image", "text_to_video", "image_to_animation", "animation_to_sprite", "image_to_model", "image_cutout", "text_to_music", "text_to_speech"}},
				"input":      map[string]any{"type": "object"},
				"model_type": map[string]any{"type": "string", "description": "用户从 arena.assets_models 返回的可用模型类型中选定的类型标签（如高模/低模）；与 provider/model 互斥，不传则平台按默认路由"},
				"provider":   str, "model": str,
				"timeout_minutes": map[string]any{"type": "integer"},
			}, "capability", "input"),
		},
		{
			"name":        "arena.assets_status",
			"description": "查询 assets_generate 的本地 job 状态（同 arena.jobs_status）。",
			"inputSchema": obj(map[string]any{"job_id": str, "project_root": projectRoot}, "job_id"),
		},
		{
			"name":        "arena.assets_pull",
			"description": "拉取已确认云端素材进 assets/<role>/ 并刷新 assets/manifest.json。注意：云端素材仅保留 3 天，生成后应立即拉取到本地备份，过期可能丢失。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot}),
		},
		{
			"name":        "arena.assets_push",
			"description": "登记通道 B 本地素材到 assets/（只登记元数据+哈希，本体留本地）；filename 用 assets/ 下的子目录相对路径（如 character/hero.png），音效须带 license。",
			"inputSchema": obj(map[string]any{
				"project_id": projectID, "project_root": projectRoot,
				"items": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			}, "items"),
		},
		{
			"name":        "arena.assets_upload",
			"description": "把本地素材文件字节上传到后台成为正式资产并返回 asset_id（经网关授权直传后确认生效）；供 image_to_image/animation_to_sprite/image_cutout 等后处理按 asset_id 引用。与 assets_push 区别：push 只登记元数据、本体不上传。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "path": str, "name": str, "type": str,
			}, "path"),
		},
		{
			"name":        "arena.assets_sfx_find",
			"description": "返回短音效联网选型指引（用途+风格+时长、CC0 优先、登记字段清单）；平台不做搜索代理。",
			"inputSchema": obj(map[string]any{
				"purpose": str, "style": str, "max_seconds": map[string]any{"type": "integer"},
			}),
		},
		{
			"name":        "arena.check",
			"description": "本地机器验收（JSON 输出，不短路一次报全）。共 9 项：project_godot / main_scene / project_layout（工程目录结构强制：脚本进 scripts/、场景进 scenes/、素材进 assets/，根目录散落 .gd/.tscn/素材直接判负）/ scripts_parse / export_ok / orientation_consistency（规格 presentation.orientation 与 project.godot [display] 宽高及 Android 方向锁一致）/ serial_init / manifest_files / aar_assembly（硬件模块启用时桥接 AAR 本体、gdap 与 android/plugins 装配齐全）。长任务：返回 job_id，轮询 arena.jobs_status 看 checks。",
			"inputSchema": obj(map[string]any{"project_root": projectRoot}),
		},
		{
			"name":        "arena.jobs_status",
			"description": "按 job_id 查询长任务状态/进度/结果/错误。",
			"inputSchema": obj(map[string]any{"job_id": str, "project_root": projectRoot}, "job_id"),
		},
		{
			"name":        "arena.build",
			"description": "本地多目标导出：web/android/arcade 及本机试玩目标 windows/macos/linux（构建前先 check，Android 需 keystore 环境变量）。长任务：返回 job_id，产物与 receipt 在结果中。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "targets": strList,
			}),
		},
		{
			"name":        "arena.preview",
			"description": "试玩：默认 native 模式拉起已构建的本机可运行版本（先 arena.build 本机目标 windows/macos/linux，返回 pid/path），无需打开 Godot 编辑器；mode=web 时托管已有 Web 构建产物并返回本地 URL。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "mode": str, "port": map[string]any{"type": "integer"},
			}),
		},
		{
			"name":        "arena.preview_stop",
			"description": "停止 arena.preview 的本地预览会话。",
			"inputSchema": obj(map[string]any{"session_id": str}, "session_id"),
		},
		{
			"name":        "arena.aar_fetch",
			"description": "构建 Android 真机街机包（Android+IO 板架构）前必做：按已验证版本矩阵从云端拉取桥接 AAR 并装配到 addons/game_arena_bridge/（只写 AAR+.gdap，不拷 Java 源码）。版本未命中矩阵返回 unsupported_version。",
			"inputSchema": obj(map[string]any{
				"project_root": projectRoot, "godot_version": str,
			}),
		},
		{
			"name":        "arena.share_web",
			"description": "本地构建 Web→打包→云端登记取直传授权→预签名直传→确认生效；随后用游戏主题图生成竖版推广海报（预留区域写入试玩二维码与街机工坊信息），保存至 OSS 并绑定分享。图片生成消耗账号积分一次，后续分享复用已保存海报不再计费（额外需 assets:generate 作用域）。返回分享链接、海报资产 id 与本地海报路径；海报失败时带出 poster_error 不阻断分享。",
			"inputSchema": obj(map[string]any{"project_id": projectID, "project_root": projectRoot, "spec_version": map[string]any{"type": "integer"}}),
		},
		{
			"name":        "arena.update",
			"description": "按 platform-manifest.json 受管清单刷新平台文件到本二进制嵌入模板版本：用户未改动的文件才覆盖，已改动记冲突跳过，已删不复活。工具二进制升级后运行。",
			"inputSchema": obj(map[string]any{"project_root": projectRoot}),
		},
	}
}

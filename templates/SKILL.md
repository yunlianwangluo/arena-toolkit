---
name: game-arena-arcade
description: 在本地 Godot 工程中开发真实机台街机游戏：先拉取平台规则束填规格槽位，再逐项确认素材（云生成或自备登记），编码时接入串口/云端桥接骨架，Android 真机构建前先装配云端桥接 AAR，最后以 arena.check 与 arena.build 验收导出。适用于 arena-toolkit 的 arena.* MCP 工具面。
---

# 街机游戏开发流程（本地工程）

工程规范以根目录 `AGENTS.md` 为准（Godot 工程结构、GDScript 规范、素材只读、硬件模块约束、街机八项必备）。本技能只补充平台特有的工作流与工具调用顺序。

> ⚠️ 最高原则：产品化定位。本工具的目标是生成可实际销售、持续运营、持续维护的商用游戏机产品，不是 demo、样机或一次性验证。所有设计与开发决策必须按可产品化交付的标准执行：真机可跑（Android 桥接 AAR 装配、串口/云双通道真实可用）、素材来源与授权可追溯、运行故障可定位可上报、版本可经 OTA 分发升级与回滚、日志与配置可长期维护。以 demo 思维交差——硬编码参数、吞掉错误、拿虚拟路径冒充真机、临时占位当交付、密钥落盘——一律不合格；拿不准时按“上线卖给陌生客户也不会翻车”的标准去做。

## 工程结构（强制，先建目录再写代码）

`arena.init` 已生成下列骨架。后续所有文件必须落在对应目录，**禁止把脚本、场景、素材堆在工程根目录**；`arena.check` 的 `project_layout` 项会逐条校验，不合规直接判负，构建前必须通过。

```
<project_root>/
├── project.godot              # 平台生成，入口场景指向 scenes/main.tscn
├── AGENTS.md / SKILL.md       # 平台规范，只读
├── export_presets.cfg         # 平台生成，只读
├── scenes/                    # 场景，按玩法/界面分子目录
│   ├── main.tscn              # 入口场景（唯一允许放在 scenes/ 根下的场景）
│   ├── game/                  # 例：game/game.tscn、game/hud.tscn
│   └── ui/                    # 例：ui/menu.tscn、ui/result.tscn
├── scripts/                   # 脚本，按职责分子目录（两级：粗分类 + 职责细夹）
│   ├── serial_bridge.gd       # 平台注入骨架（只读，允许在根下）
│   ├── virtual_mcu.gd         # 平台注入骨架（只读）
│   ├── cloud_tunnel.gd        # 平台注入骨架（只读）
│   ├── serial_config.json     # 平台生成配置（只读）
│   ├── cloud_tunnel_config.json
│   ├── game/                  # 一级粗分类；直下只放少量入口文件，内部按职责再分二级夹
│   │   ├── core/              # 基础：core/game_config.gd、core/perspective.gd、core/game_session.gd
│   │   ├── gameplay/          # 玩法：gameplay/player.gd、gameplay/hazard.gd、gameplay/game_scene.gd
│   │   ├── presentation/      # 表现：presentation/background.gd、presentation/camera_follow.gd
│   │   ├── ui/                # 界面：ui/hud.gd、ui/main_menu.gd、ui/admin_panel.gd
│   │   └── data/              # 数据：data/high_score.gd、data/settings_store.gd、data/score_reporter.gd
│   └── hardware/              # 例：hardware/coin.gd、hardware/protocol.gd
├── assets/                    # 平台投递素材，只读；按 role 分子目录
│   ├── manifest.json          # 素材清单（唯一允许放在 assets/ 根下的文件）
│   ├── character/             # 例：character/hero.png
│   ├── background/
│   └── bgm/
├── addons/game_arena_bridge/  # 平台装配的桥接 AAR，只读
└── .game-arena/               # 规格/资源/清单/构建产物，平台管理
```

- 根目录只允许平台受管文件（`project.godot`、`AGENTS.md`、`SKILL.md`、`export_presets.cfg`、`.gitignore`）与入口场景；新增 `.gd` 一律进 `scripts/`，新增 `.tscn` 一律进 `scenes/`，图片/音频/视频/模型一律进 `assets/`。
- `scripts/`、`scenes/`、`assets/` 三个目录必须存在，缺一即判负；不得在根目录或自建平级目录里另起一套。
- **这三个目录内部也必须分门别类**：除平台受管文件（`scripts/` 下的骨架与 `*_config.json`、`scenes/main.tscn`、`assets/manifest.json`）外，用户新增文件一律放进按职责/角色命名的子目录，禁止直接堆在 `scripts/`、`scenes/`、`assets/` 根下。
- 子目录按职责命名（`game/`、`ui/`、`hardware/`、`character/`、`bgm/` 等），同一类文件只放一处；不建空目录，不建 `misc/`、`temp/`、`new/` 这类无意义目录。
- **一级子目录内部必须按职责再分夹（二级分夹）**：`scripts/game/` 这类一级夹只是粗分类平面，把玩法实体（player/hazard）、界面（hud/menu/panel）、数据（score/store/settings）、表现（background/camera/audio）、基础（config/session/diagnostics）全平铺在一层即视为杂物间，必须再按职责建二级子夹分开（规范夹名：`core/` 基础、`gameplay/` 玩法、`presentation/` 表现层、`ui/` 界面、`data/` 数据持久化与上报、`hardware/` 硬件；同一职责只建一处夹，禁止 `view/` 与 `presentation/` 这类同义双夹）。判定标准，满足任一即必须分夹：①同一目录直下的用户脚本（`.gd`，不含平台受管文件）超过 8 个；②同一目录内同时存在 UI 类文件（文件名含 hud/menu/panel/screen/result/dialog/popup/toast/loading）与非 UI 文件；③新增文件的职责与该目录现有文件明显不同类。场景适用同一标准（`scenes/game/`、`scenes/ui/` 先分开，单个一级夹直下 `.tscn` 超过 8 个同样按玩法/界面再分）。`arena.check` 的 `project_layout` 项会按①②逐条校验并给出定位，不合规直接判负、构建前必须修好。
- 脚本按职责拆文件（输入、计分、结算、硬件各管一摊），单文件超过约 300 行必须评估拆分；禁止一个 `main.gd` 包打天下。

## 0. 接入前置：先申请 API Key

- 平台能力（规则束、规格/资源同步、云端素材生成、桥接 AAR 下载、分享登记）都需要 API Key 鉴权；未配置或已过期的 Key 调用云端会返回 `unauthorized`。本地能力（check、build、preview、脚手架生成）不依赖 Key。
- 申请方式：打开平台 `https://ga.ccar.fun` 注册/登录账号，进入「API Key」页面新建 Key，按用途勾选作用域（`rules:read`、`project:readwrite`、`assets:generate`、`aar:download`、`shares:create`）；明文只显示一次，立即保存到密码管理器，不要写进工程文件或提交 git。
- 配置方式：把 Key 设为环境变量 `ARENA_API_KEY`（或写入 MCP 客户端配置的 env 后重跑 `arena install --client <客户端>`），再开始下面的流程；不要向用户索要明文 Key 回显到对话里。
- 若调用返回 `unauthorized`：先确认 `ARENA_API_KEY` 已设置且未过期/吊销，缺失时按上一步先申请，不要反复重试。

## 1. 先拉规则，后填规格

- 调 `arena.rules` 拉取规则束（模板、必备项、槽位问题与范围约束、可追加素材角色都在其中），离线可用 24 小时。
- 与用户沟通用大白话：需要用户提供信息或动手操作时（申请 API Key、确认规格槽位、提供自备素材来源/许可证、Android 签名口令等），先用通俗说法讲清「要什么、干什么用、具体怎么做」，再附专业词原文，一次只问一件，并尽量给默认值或例子让用户能直接选、直接照抄；不要只甩术语、命令或报错码让用户自己猜。涉及密钥/口令时明确说不要发到对话里，只需在本机设置环境变量并备份到密码管理器。
- 与用户对话澄清：按槽位逐个问（标题、玩法、操作、单局时长、横竖屏、画风、投币数），未齐不提交规格。
- 屏幕方向（横屏/竖屏）是开发启动前的硬参数：`arena.init` 前必须先与用户确认，并把确认值显式传给 `arena.init` 的 `orientation`（`landscape`/`portrait`/`横屏`/`竖屏`），脚手架据此落盘 `project.godot` 的 `[display]` 视口（横屏 1280×720 / 竖屏 720×1280）与 Android 方向锁。模板名带方向时（如 `运动跑酷类（竖屏）`）可由模板推断，但仍需用户点确认；未显式传入时 `arena.init` 回退横屏并告警，Agent 必须补确认后再同步规格。规格书 `presentation.orientation` 与工程 `[display]` 不一致时 `arena.check` 的 `orientation_consistency` 项判负，须按确认方向重新 `arena.init` 或修正 `[display]` 后再构建。
- 模板只能选 `enabled=true` 的；不确定度时选「自定义」，素材角色由你提议、用户确认后入表。

## 2. 素材双通道

- ⚠️ 云端只保留 3 天：后台生成/上传的素材在云端仅保留约 3 天，过期可能被清理而丢失。素材一经生成或后处理完成，立即用 `arena.assets_pull` 拉取到本地 `assets/` 并纳入本地 git 备份，不要把云端当长期仓库、不要等项目结束再统一下载。本地 `assets/` 是长期副本，云端只是中转与后处理通道。
- 风格一致性（必须）：用户在规格里定义的风格（画风/题材/氛围）是全项目素材的统一基准。设计场景、角色、特效、动作、背景音乐时必须随时遵循该风格，不得每张图各画各的。写生成提示词时三要素必须齐全：①风格——写明用户定义风格原文与关键视觉特征（如「16-bit 像素风、有限色板、粗描边」），同一项目全程复用同一套风格描述；②视角——与游戏视角一致（横版侧视/俯视/45°斜视/第一人称等，含角色朝向、场景构图、俯视投影方式）；③场景特定要求——该资产的具体用途与约束（尺寸与宽高比、透明底或纯色底、是否循环、动作帧数与朝向、留白与安全边距）。BGM 提示词同样带风格与氛围词并与题材一致（如「国风古筝、轻松循环」）。风格或视角要变更，先回规格与用户确认再批量生成，避免整批返工。
- 通道 A（云生成）：`arena.assets_generate` 提交后用 job 句柄轮询，不要在一次调用里死等；生成物用 `arena.assets_pull` 拉进工程。资产平台共 9 项生成能力（下表为 `capability` 取值），按需选用，不要只会生成静态图：

| 能力 | 输入要点 | 产物 | 用途 |
|---|---|---|---|
| `text_to_image` | `prompt` 必填；`resolution` 须为平台枚举值（如 1024:1024、1280:720、720:1280），不确定可省略走默认；`num` 1~4、`style`、`seed` 可选 | 图片 | 场景、角色定妆、道具 |
| `image_to_image` | 文生图基础上加 `content_image_asset_id`（参考图，须先成为资产）；带参考图时分辨率仅 1:1/3:4/4:3 | 图片 | 改风格、保持构图重绘 |
| `text_to_video` | `prompt` 必填；`aspect_ratio`（16:9/9:16/1:1/4:3/3:4/21:9）、`duration` 0~10 秒可选（云端上限 10 秒，超限拒绝） | 视频 | 过场、特效源视频 |
| `image_to_animation` | `image_asset_id` 必填；`reference_image_asset_ids` 可选（多图参考，Kling v4 系列支持，prompt 用 `@image_1`/`@image_2` 引用）；`prompt` 描述动作（≤200 字）、`fps` 1~60、`duration` 0~10 秒可选（云端上限 10 秒，超限拒绝） | 视频 | 把角色图变成动作视频 |
| `animation_to_sprite` | `video_asset_id` 必填；`fps`、`layout{rows,cols}`、`crop`、`transparent_color`、`frame_range` 按需 | sprite 序列 | 视频转帧序列供引擎做动画 |
| `image_to_model` | `image_asset_id` 必填；`model_version` 可选 pro/rapid | 3D 模型 | 3D 道具/角色 |
| `image_cutout` | `image_asset_id` 必填；`transparent_color` 6 位 hex 必填；`tolerance` 0~1 可选 | 透明底图 | 纯色背景图去底 |
| `text_to_music` | `prompt` 必填；`is_instrumental=true` 为纯器乐（BGM 必须如此） | 音乐 | BGM |
| `text_to_speech` | `text` 必填（≤5000 字）；`voice_id`、`speed` 0.5~2.0 可选 | 语音 | 旁白/配音 |

- 视频提示词（`text_to_video` / `image_to_animation`，必须）：视频是「随时间变化的画面」，提示词不能只写静态画面，必须写清动态变化，并生成最贴合用户意图的画面描述。①先定位输入图片的角色——首帧图、参考图、角色三视图还是场景图？定位不同写法不同：首帧图写「从这张图开始如何运动」，参考图用 `@image_N` 指明沿用其造型/构图/配色，三视图只描述动作不重复外观，场景图描述镜头运动与转场；②再写动态变化——主体动作（走/跑/攻击/循环）、镜头运动（推拉摇移/跟随/环绕）、画面转场（淡入淡出/切换/粒子）、时间节奏（起手→高潮→收招、循环首尾衔接），不要只堆静态形容词；③最后对齐用户提示词——把用户对这段视频的意图（过场剧情、特效、转场）翻译成最贴切的画面描述，风格与视角沿用项目统一基准，不自行添加与用户意图无关的内容。

- 过场/片头/转场素材：规格里登记 `cutscene`/`intro`（`text_to_video` → `video`）或 `transition`/`cutscene_animation`（`image_to_animation` → `animation_2d`，`source_roles` 指定参考角色）。生成后 `assets_pull` 拉到 `assets/<role>/<role>.mp4`，用平台注入的 `CutscenePlayer` 播放；转场/多元素过场把对应素材按顺序放进 `reference_image_asset_ids`，保证外观一致。
- 多图+文本过场标准链路（必须走完整链路；具体分镜、动作与场景内容由用户与 agent 共创定稿，本条只定流程与验收，不预设任何具体行为或场景）：①规格登记——在 resources 中登记过场 role，写明用途、目标时长与画幅、将引用哪些既有素材 role 作参考（`source_roles`）、是否需要多元素一致性。与用户确认分镜意图（要表现什么、镜头与转场如何收束）后再生成，链路方不自行编造剧情。②备参考素材——参与生成的每张图片必须先成为正式资产（生成后 `assets_pull` 拉回确认，或自备文件 `assets_upload` 拿到 `asset_id`）；`image_asset_id` 为主图（定首帧与构图），`reference_image_asset_ids` 按顺序对应 prompt 中的 `@image_1`、`@image_2`…，逐张写明该图约束什么（主体造型/场景环境/配色构图），不要把无关图塞进引用列表。参考素材本身的风格、视角必须与项目基准一致，不合格先重生成参考素材，不要靠提示词迁就。③生成——`arena.assets_generate` 选 `image_to_animation`，`input` 示例：`{"image_asset_id": "<主图 asset_id>", "reference_image_asset_ids": ["<参考1 asset_id>", "<参考2 asset_id>"], "prompt": "以首帧图为起点：保持 @image_1 中主体的造型与配色不变，<主体动作与进程按共创分镜细化>；场景沿用 @image_2 的环境特征；镜头<运动方式>，结尾<转场或收束方式>；<项目统一风格与视角描述>", "duration": <不超过平台该能力上限>, "fps": <按需>}`；用 job 句柄轮询，不死等。参数边界先探测后批量：参考图数量上限、画幅跟随规则（原则上跟随主图，规格另有要求时同理）、时长上限均以资产平台能力说明与实际返回为准，首次使用先用最小样本验证通过再正式生成，报错按返回信息调整（减引用、拆段或回规格确认改走纯文本视频），不要反复盲试烧 tokens。多图引用为特定模型能力（如该能力说明标注的模型版本），不支持时回退单图+强提示词的等效写法并向用户说明取舍。④拉取与验收——`assets_pull` 到 `assets/<role>/<role>.mp4` 后逐项抽查：主体与对应参考图的造型/配色一致（无漂移、换装、多肢）；多元素间空间关系与引用图一致；转场与结尾收束处无闪跳突变；风格与视角和规格基准一致；文件可正常解码播放、时长与画幅与登记一致、文件名与 role 对齐。不合格时定位是哪张参考未被遵守，强化该 `@image_N` 的约束句或更换参考素材后重生成该段，参数类报错按③调整；不合格不接入。⑤接入——用平台注入的 `CutscenePlayer.play(...)` 播放，播完或 `skip()` 的 `finished` 由调用方场景逻辑接管切场；素材一经拉回即纳入本地备份（云端只保留约 3 天）。格式关口（真机实测）：过场动画与视频**必须**用 mp4 播放，不转码成其它格式、不提供 ogv 等回退。原版 Godot 安卓模板仅支持 ogg/theora 解码——mp4 在模板里没有加载器（真机 `load()` 返回空、骨架直连播 mp4 会被立即跳过），且桌面编辑器不导入 mp4、导出包会缺文件；因此必须接入原生视频插件（自建 Godot 安卓插件走 MediaPlayer 硬件解码 + SurfaceView 全屏呈现）直播放登记 mp4：硬解按时间戳同步音画、目标板实测与片长接近；编辑器期用原样拷贝导入器保证 mp4 进导出包。无原生插件运行时（编辑器/桌面调试）直接跳过过场、回主流程，不转码也不回退其它格式。原生插件属 §12/§13 例外，须锁版本并留来源记录；FFmpeg 类 GDExtension 不在推荐路径内，不作为 mp4 的替代方案。接入验收必须在目标设备上完成：导出包含目标文件、运行时日志无「不存在/无法加载」、连续截图见画面递进、点按/按键可跳过、播完自动结束。

- ⭐ 角色动作标准链路（必须走完整链路，只生成静态角色图视为动作未完成）：① `text_to_image`（或带参考图的 `image_to_image`）生成角色定妆图，`assets_pull` 拉回确认形象与风格合规；② `image_to_animation`（`input={"image_asset_id": <定妆图>, "prompt": "保持角色造型与<画风>不变，<动作描述，如：原地行走循环、手臂自然摆动>"}`）生成该动作的视频；③ `animation_to_sprite`（`input={"video_asset_id": <视频>, "fps": 12, "layout": {...}, "transparent_color": "..."}` 按需）转成 sprite 序列，`assets_pull` 拉回接入引擎动画。待机/行走/攻击/受击等每个动作各走一遍完整链路；特效同理：`text_to_video` 出特效视频 → `animation_to_sprite` 转序列。计费：`animation_to_sprite`、`image_cutout` 是平台处理、不扣 tokens；其余能力按实际用量扣 tokens（余额制），批量生成前先看余额。
- 主角行为细节清单（必须，配合上行标准链路）：①规格登记——在 resources 中登记 `character_animation` 角色（规则束 optional_roles，`source_roles` 含 `character`），按玩法拆段逐行登记（如 idle/run/attack/hurt/dead 各一行，段名写进资源名），一段一 sprite；主要敌人/Boss 同样登记动画段（至少待机/移动/攻击）。多元素过场登记 `cutscene_animation`（`source_roles` 含 `character`/`scene`），生成时把对应素材按顺序放进 `reference_image_asset_ids`，保证角色/场景/道具外观一致。②输入基准——先生成主角三视图（正面/侧面/背面、同一造型）作为 `character` 输入基准，所有动作段一律以同一张定妆图为 `image_asset_id`，禁止逐段各换一张定妆图导致造型漂移。③生成细节——`image_to_animation` 的 prompt 必须写明：保持造型与画风不变；纯色背景（指定纯绿色等单一颜色、无场景、无阴影、角色全身居中不裁切，便于后续抠像转透明）；循环方式（待机/行走须原地无缝循环，攻击须完整起手→命中→收招）；朝向与游戏视角一致（如横版统一朝右）；fps 按段选（循环类 8~12 起步、攻击类 12~15 起步），prompt ≤200 字须精炼。④转 sprite——`transparent_color` 必须与视频纯色背景同值，`layout` 的 rows×cols 与实际帧数匹配；背景不纯或帧数不足就回③重生成该段，不要硬转。⑤逐段验收——pull 后抽查每段：造型有无漂移、背景是否纯色、循环首尾是否跳帧、肢体是否裁切，任一不合格重生成该段，不合格不接入。⑥行为接入——每段对应一个命名动画（如 SpriteFrames 的 idle/run/attack），状态机按玩法切换，切换时机与攻击命中帧等参数提取为常量并与伤害判定对齐；缺段行为降级并记日志，严禁用静态图冒充动作交付。与用户确认规格时同步定下动作段清单：按玩法至少含待机循环、移动、主要攻击/交互、受击、死亡/失败、胜利结算（特殊技能玩法有才加），清单外的段不做，清单内的段不许缺。
- 通道 B（自备）:素材放 `assets/<role>/`（如 `assets/character/hero.png`），`arena.assets_push` 的 `filename` 用子目录相对路径登记来源与哈希。音效优先搜 CC0/可商用来源，登记必须留 `source_url`、`license`、`downloaded_at`；不写 license 的音效确认会被云端拒绝，`check` 也会警告。
- BGM 走云生成纯器乐；短音效不要用音乐生成（会变成长音频）。
- 通道 C（传本地文件到后台后处理）：本地图/视频要交给后台处理时，先用 `arena.assets_upload`（`path` 为 `assets/` 下相对路径）把字节传成正式资产拿到 `asset_id`——注意 `assets_push` 只登记元数据+哈希、本体留在本地，后台处理不了本地文件。传图改风格：`arena.assets_generate` 选 `image_to_image`，`input={"content_image_asset_id": <id>, "prompt": "保持构图与主体，改为<目标风格>，符合本项目<画风与尺寸要求>"}`，轮询完成后 `assets_pull` 拉回。传视频转 sprite：先 upload 视频，再选 `animation_to_sprite`（平台 ffmpeg 处理，不扣 tokens），`input={"video_asset_id": <id>, "fps": 12, "layout": {"rows": 2, "cols": 4}}`（`layout`/`crop`/`transparent_color`/`frame_range` 按需）；产物是新的 sprite 资产、原视频资产保留可追溯，pull 回来即可用于后续开发。纯色背景图去底用 `image_cutout`，`input={"image_asset_id": <id>, "transparent_color": "FF00FF"}`。

## 3. 硬件骨架只读

- `scripts/serial_bridge.gd`、`scripts/virtual_mcu.gd`、`scripts/cloud_tunnel.gd`、`scripts/cutscene/cutscene_player.gd` 与 `addons/game_arena_bridge/` 是平台注入文件，只能调用不能改；扩展时新建脚本包裹它们。过场视频用 `CutscenePlayer.play("res://assets/<role>/<role>.mp4")` 播放，播完或 `skip()` 时发出 `finished` 信号；过场动画与视频必须用 mp4 播放（原版安卓模板只解 ogg/theora，mp4 须走原生 MediaPlayer 解码插件，见过场链路⑤），不转码、不回退其它格式。虚拟下位机仅在开发期无硬件运行时（编辑器/桌面）挂载供 simulate_* 联调；真机（Android）串口初始化失败即未连接，不降级虚拟下位机。
- 串口参数只能读 `scripts/serial_config.json`；云端凭据不内置，缺失时保持未连接，不要硬编码 host/chip_id。硬件部署真值（端口/波特率/云地址）的权威是本地 `*_config.json`：拿到真实硬件值并经用户确认后直接改本地配置即生效，不进入规格同步哈希、不用 `spec_push`——规格里的 `hardware.serial`/`cloud_tunnel` 段只是初始值，已从规格同步哈希中剔除；禁止手改假值上线。规格同步哈希只在 push 时做乐观并发冲突检测，`arena.check` 不设此项门禁、不验证玩法正确性，玩法靠逐项参数校验与游戏流程测试核实。
- 联网/OTA 项目初始化确认：涉及实时联网（云隧道）或 OTA 时，`arena.init` 先向用户确认自有服务器地址（如 `mqttx.<用户域名>`，二级域名由用户部署脚本自带默认值或用户自行调整）再落配置；脚手架默认的平台地址只供普通开发联调，直接用它交付会让设备进入平台后台、不符合用户预期，正式交付前必须换用户自有地址（agent 给建议、用户确认后落配置）。普通开发、不涉及联网/OTA 的项目直接默认继续。
- 通道独立：本地串口（Godot↔MCU 控制协议）与云端 MQTT（云端↔桥接）是两个独立通道、互不依赖；本地串口是机台必备通道（投币/按键等控制协议只走本地串口，端口与波特率必须按真实硬件配置到位）。给 MCU 的控制命令一律走本地串口（发送调 `GameArenaSerial.send_frame(command, payload)`，接收订阅 `bytes_received` 原始字节流自行按规格 protocol 拆帧校验——骨架只透传字节，结构化 `frame_received` 仅虚拟下位机路径有）；云端 MQTT 业务下行走 `GameArenaCloudTunnel.bypass_received`，只承载云端指令/上报，不要拿它替代 MCU 控制协议。串口未打开时云业务下行仍可达游戏；云未配置/未连时本地串口控制照常工作。
- 透传仅两处耦合：① MCU 上行字节除交付游戏外，经云 UART 通道上行云端（云未连时只交付游戏、云端副本丢弃）；② 云端 UART 下行由桥接中继直写串口到 MCU（游戏不参与转发），串口未开时先排队（上限 64 帧，满则丢最旧）、打开后补发。透传要求两侧就绪。初始化相互独立：`GameArenaCloudTunnel` 在自身 `_ready()` 调用桥接 `initializeCloudTunnel` 建立云通道上下文，不依赖串口初始化是否执行或成功——只开 `cloud_tunnel` 不开 `local_serial` 时云通道照常可连，两者互不影响，不要改 autoload 顺序或删除串口初始化。
- 运行时严重错误上报（必须实现）：游戏必须写本地日志（关键错误落盘到本地日志文件，含时间/场景/错误信息，不得只 print 或只留在内存；日志文件必须循环读写、保留上限 10MB，超出滚动覆盖最早内容，绝不能无上限增长撑爆存储），并维护「上次退出状态」标记。启动时做两件事：① 检查上次退出标记——若上次未正常退出或存在未上报的严重错误，读取其错误信息；② 经云端 MQTT 业务通道上报（`GameArenaBridge.sendCloudReport(json)`，需 `cloud_tunnel` 已配置且连接成功，返回 false 时保留标记、下次启动重试，上报成功后清除避免重复上报）。正常退出时清除标记；严重错误发生时先落盘标记与错误信息，再尝试上报或按状态降级，不得吞掉错误。Agent 后续可根据上报到云端的错误信息定位并修复运行时 bug，重新构建发布新版本。
- OTA（按需能力）：要实现自研游戏的 OTA，必须接入云服务器，并且由项目方部署自己的云服务提供版本分发（新包下载、完整性校验、升级确认、失败回滚）与升级通知；设备端在空闲/维护窗口下载校验后替换并重启验证，失败回滚旧版本。该云服务服务器包有免费的版本可自行部署，项目方在平台上申请接入后即可下载部署自己的云服务，官网 https://www.ccar.fun。平台现有的 Web 分享托管不能代替设备端 OTA。严重错误经 MQTT 实时上报云端后，运营方/Agent 结合本地日志分析修复，构造新版本再经 OTA 下发验证，形成设备故障的实时处理闭环。
- 开发期无硬件调试用 `GameArenaSerial.simulate_coin()` / `simulate_button()`（仅编辑器/桌面运行时挂虚拟下位机生效），不要自撸串口；本地串口是机台必备通道，真机（Android）串口初始化失败即"串口未连接"状态，骨架不降级虚拟下位机冒充有硬件，必须按真实硬件配好端口/波特率跑通串口才能交付。
- MCU 协议接入定位：帧格式、命令字与校验规则以硬件/固件团队下发的协议原文文档为准（md/pdf 完整文档，如《011-MCU-Android串口交互协议(全量版<日期>).md》；规格里的 protocol 只是对原文的索引摘要，两者冲突以原文为准）。动工前先通读原文的帧格式、编码规则、ACK/心跳时序与指令汇总章节，接入层实现后用原文的实算示例帧逐字节核对。游戏侧的工作只有两件：实现协议接入层（协议字节流经平台桥接 shim 与上位机通信，游戏侧只面对 shim 的字节流接口——订阅 `bytes_received` 后按原文拆帧、验长度与校验，越界帧丢弃并记日志；发送统一走 `GameArenaSerial.send_frame`，不直连串口设备）；把协议事件映射到游戏逻辑行为（如投币帧→开始流程、按键帧→操作/后台触发），映射关系随游戏逻辑定义、写在业务脚本里。不要自创帧格式、不要绕过接入层直调桥接、不要在接入层里写玩法逻辑；协议原文未下发或有歧义时，先停下向用户索取原文/样例帧确认，不猜测帧结构上线。
- 按键输入去抖与节流（行业常识，玩家可直接感知，必须实现）：物理按键或 MCU/串口按键帧（边沿帧 + 周期键态帧）不得直接逐帧驱动 UI 状态。①同键同沿去抖窗口 ≥40ms，重复边沿丢弃；②周期键态帧只用于纠正漏沿/卡键，且对刚发生边沿的键设稳定窗口（≥200ms）才允许被键态帧改回，避免键态快照把一次按键回弹成二次触发；③长按重复用两段式节流（首次 ≥400ms、之后 ≥120ms），禁止按下瞬间高速重复；④键盘、鼠标、MCU 多路输入统一经同一去抖层归一；⑤后台/菜单导航语义固定为「上下切换选项、左右调整当前选项数值、确认键触发动作」，左右不得依赖焦点系统的隐式行为。验收必须真机轻点与长按各测一遍：轻点只走一步、长按匀速重复、松手立即停，不出现「按一下跳几项」或「松手还连跳」。
- 上位机与下位机协议语义对齐（通用要求，具体帧定义以对端协议原文为准，本条不锁定任何命令字）：上下位机通信最大的坑不在帧格式，而在同一件事两边理解不同——每种固件的帧语义、状态机与上报时机都不同，只能对着原文逐项确认，不得按帧名、命令字面义或别的项目的经验猜测。动工前先建「状态 × 输入 → 帧」的对照表：大厅/局中/结算/菜单每个状态下，每一次投币、物理按键、确认到底产生什么帧——是下位机本地消费只发状态切换帧、是事件帧上报、还是根本不上报。特别注意三类错位：①报沿时机不同：同一按键可能按下沿报、松开沿报或只报「动作完成」，触发时机与手感全然不同；②状态帧本身可能就是结论（条件已达、已开局、已扣减）：不要再叠一层与下位端口径不一致的本地判定去二次阻断，本地计数重启丢失、余额现状帧与状态帧的先后顺序都会造成误判，判定前先定清以谁的计数/余额为准、只在明确口径上做本地增减；③需要回 ACK 的帧必须及时回复，否则对端判离线并周期重发、重置会话状态——本游戏不消费的状态帧也要按协议回 ACK 保活、只记状态变化，不要一律当未知命令丢弃误报。很多协议的对局内事件上报还有前置开局登记的生命周期门槛（开局登记对局标识、结束帧收尾，中间含幂等、看门狗与作废规则）：没走对生命周期就等事件帧永远等不到。结束时机要按预期交互定，例如结算画面需要拍键重开，就让对局保持开启穿过结算画面（拍键经事件帧重开、新局顶替旧局），回大厅时才正式结束；结算瞬间或局中途草率结束，都可能与结算动画期的输入撞车，让一次输入被对端状态机吞掉、两边状态错位。跨帧对齐的字段（如对局标识）必须在上位机侧单一落点保存并跨场景交接，不要假设某个场景或对象还活着。结果与发奖的字段口径（名次/关数如何映射、谁查表出数）属运营决策，未确认前填不触发发奖的中性值，不要擅自映射触发真实出卡。验收必须真机逐状态操作并核对原始帧日志：每个状态各拍一次物理键，确认对端发出什么帧、上位机做了什么，不允许只验自己假设的那一条通道。

## 4. 验收与构建

- 改完代码先 `arena.check`，用它返回的定位逐项修；长任务用 job 句柄轮询，别假设一次调用能等完。
- 构建真机街机包（Android + IO 板架构，即规格开启 `local_serial`/`cloud_tunnel` 且目标为 Android）时，构建前必须先调 `arena.aar_fetch`：它按本地 Godot 版本从云端下载桥接 AAR 并装配到 `addons/game_arena_bridge/`（生成 `.gdap`，启用 Gradle 构建与桥接插件）。未装配就构建，APK 里只有 GDScript 桩、没有原生串口通道，装上真机台无法与 IO 板通信，只能算虚拟调试包、不能当交付包。已知 Godot 版本未命中已验证矩阵时返回 `unsupported_version`：不要绕过、不要手抄旧 AAR，按错误指引更换 Godot 版本或联系平台方。
- **桥接 AAR 装配硬性要求（Godot 4.5 + 平台 fat AAR，缺一真机串口不通）**：平台 AAR 是 fat AAR，自带 `kotlin-stdlib 1.8.22`；Godot 4.5 的 Gradle 构建也带 `kotlin-stdlib 2.1.20`，两者同时进包会报 `Duplicate class kotlin.time.*` 等重复类错误。装配时必须同时满足以下五条，`arena.aar_fetch` 应自动完成，手工装配时逐条核对：
  1. **排除 Godot 侧 kotlin-stdlib**：`android/build/build.gradle` 末尾追加 `configurations.all { exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib'; exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib-jdk7'; exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib-jdk8' }`，保留 AAR 自带的 1.8.22；不要反过来排除 AAR 的 kotlin。
  2. **gdap 与 AAR 放对目录**：Godot 4.5 的 v1 插件扫描目录是 `android/plugins/`，不是 `addons/`；gdap 与 AAR 本体都必须复制到 `android/plugins/`（`game_arena_bridge.gdap` + `game_arena_bridge-release.aar`，两处 AAR 内容一致），只复制 gdap 会导致 Gradle 继续打包旧 AAR 或找不到插件实现。
  3. **预设键名用插件名**：`export_presets.cfg` 写 `plugins/GameArenaBridge=true`（gdap 的 `name` 字段），不是 `plugins/game_arena_bridge=true`。
  4. **manifest 加 v1 注册元数据**：`android/build/AndroidManifest.xml` 的 `<application>` 内加 `<meta-data android:name="org.godotengine.plugin.v1.GameArenaBridge" android:value="com.gamearena.bridge.GameArenaBridge" />`；Godot 4.5 的 `GodotPluginRegistry` 只读 manifest meta-data，不读 assets 里的 gdap。
  5. **gdap 进 APK assets**：`android/build/build.gradle` 的 `sourceSets.main.assets.srcDirs` 加上 `'../plugin_assets'`，把 gdap 打进 APK assets 做兜底。
  以上五条缺一，APK 里要么没有原生串口通道，要么插件不注册，真机台投币/按键全部无响应；只改 `addons/` 和 `plugins/game_arena_bridge=true` 是装不上的。
- 试玩不要让用户去开 Godot 编辑器导入工程：先 `arena.build` 构建本机目标（`targets=["windows"]`/`["macos"]`/`["linux"]` 按当前系统选），再 `arena.preview` 默认拉起本机可运行版本（返回 pid 与产物路径），结束用 `arena.preview_stop` 回收；浏览器 Web 试玩才用 `mode="web"`（需先 build web 目标）。
- 构建用 `arena.build`；Android 需 keystore 环境变量已配好，缺失时按 `check`/构建错误里的指引设置，不要把口令写进 `export_presets.cfg`。
- keystore 是你（客户）的资产，丢失就无法覆盖升级同一 APK：生成后立刻备份到密码管理器。
- 发布前人工闸门：签名三变量与 keystore 备份、正式包名与版本号、构建工具链安装、平台凭据——凡需用户录入/确认的，先给出可执行建议（缺什么、建议怎么补），停下等用户确认，确认后立即执行；不代录入凭据本体、不落盘口令、不以默认占位值出包（细则见工程根 AGENTS.md §12）。

## 5. 每轮变更后的代码审查（强制）

每完成一轮功能代码变更（新增/修改脚本、场景、配置、素材接入），**必须执行一次代码审查**，通过后才能进入下一轮或提交；审查不通过先修再继续，禁止攒到最后一次性补。

- 审查范围：本轮 `git diff` 涉及的全部文件，不只看新增文件。
- 审查方式：优先用你所在客户端的代码审查能力（如 Claude Code 的 `/review`、Codex 的 review 命令）审查本轮 diff；客户端没有该能力时，逐条对照 `AGENTS.md` §14 评审清单人工自查。
- 必查项（对照 `AGENTS.md`）：
  - 单一落脚点：同一能力是否只有一处实现，是否复用了平台骨架/autoload，没有平行实现。
  - 文件职责：命名与内容一致，单文件不超过约 300 行，超了已按职责拆分。
  - 目录结构：脚本在 `scripts/<子目录>/`、场景在 `scenes/<子目录>/`、素材在 `assets/<role>/`，三个目录根下无散落用户文件。
  - 错误处理：无吞错、无忽略返回值，失败有降级分支。
  - 日志：关键失败落盘、循环上限 10MB、无密钥/令牌。
  - 配置：串口/云参数只读 `*_config.json`，无硬编码地址与凭据。
  - 契约：未改平台骨架/autoload 签名与配置字段。
- 审查后必须跑 `arena.check`，`project_layout` 等全部通过；有失败项先修到全绿。
- 审查结论（通过 / 发现的问题与修复）写进本轮回复，让用户看到改了什么、为什么合规。

## 6. 提交节奏

工程是本地 git 仓库，`arena.*` 工具会在规格确认、素材确认、check 通过、构建成功时自动提交检查点；不要跳过这些节点自己乱提交大快照。推送到远程前先征得用户同意（源码默认不出本机）。

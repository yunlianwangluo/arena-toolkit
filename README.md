# arena-toolkit

GameArena 街机平台的本地开发工具包。它把「云端平台能力」与「本地 Godot 游戏工程开发 / 街机机台硬件设计」串成两条可交付流水线：软件分支走规则 → 规格 → 素材 → 编码 → 验收 → 构建 → 试玩，硬件分支主线走概念图/效果图 → 3D 参考 → 本地 CAD 建模 → 评审 → 工程图/打样 → Web 3D 分享，机台装饰/印刷设计作为独立平行流程、获取必要设计前置条件后开展。

交付物是**可实际销售、持续运营的商用街机产品**，不是 demo 或样机。

- 平台官网 / API Key 申请：<https://gf.ccar.fun>
- 自研 OTA 云服务（可选，自行部署）：<https://www.ccar.fun>

## 它解决什么问题

| 环节 | 工具提供的能力 |
|---|---|
| 需求与规格 | 拉取平台规则束（模板、槽位、范围约束、素材角色），规格书与云端双向同步（哈希乐观并发） |
| 素材 | 9 项 AI 生成能力（生图/生视频/视频转 sprite/3D/抠图/BGM/语音）+ 本地素材登记 + 本地文件上传后处理 |
| 工程骨架 | 一键生成 Godot 4.x 工程：规范文件、串口/云隧道骨架、导出预设、git 仓库 |
| 硬件设计 | `arena.route` 分流硬件设计分支，`arena.hardware_init` 登记 `hardware` 项目并下发硬件设计流程 Skill（概念图/效果图 → 3D 参考 → 构型设计门禁 → 本地 UG/SolidWorks 建模 → 实时评审 → 工程图/打样 → Web 3D 分享；机台装饰/印刷设计独立平行，按必要设计前置条件产出 LOGO、顶灯装饰画、外壳丝印画、控台美术图等），不生成 Godot 脚手架 |
| 硬件接入 | 平台注入 `GameArenaSerial` / `GameArenaCloudTunnel` autoload，本地串口为机台必备通道（端口/波特率按真实硬件配置），虚拟下位机仅开发期无硬件联调用 |
| 验收 | 本地机器验收（目录结构、串口初始化、素材清单、规格一致性等），JSON 输出可逐项定位 |
| 构建 | 多目标导出：web / android / arcade / 本机 windows·macos·linux |
| 试玩 | 直接拉起本机可运行版本，无需打开 Godot 编辑器 |
| 真机 | 按 Godot 版本从云端拉取并装配桥接 AAR（Android + IO 板架构） |
| 分享 | Web 构建打包上传，返回可过期/吊销的分享链接；Agent 侧用游戏主题图生成推广海报（二维码+平台信息）保存至 OSS |

## 两个可执行文件

| 二进制 | 用途 |
|---|---|
| `arena-mcp` | **唯一 Agent 接入形态**。MCP stdio 服务，stdout 只输出 JSON-RPC，日志走 stderr |
| `arena` | 调试与人工入口。同二进制子命令，内部复用同一套工具实现，不作为 Agent 接入路径 |

## 快速开始

### 1. 申请 API Key

登录 <https://gf.ccar.fun> → 「API Key」页面新建 Key，按用途勾选作用域（`rules:read`、`project:readwrite`、`assets:generate`、`aar:download`、`shares:create`）。明文只显示一次，存进密码管理器，**不要写进工程文件或提交 git**。

### 2. 构建

```bash
go build -o arena.exe ./cmd/arena
go build -o arena-mcp.exe ./cmd/arena-mcp
```

纯 Go 实现（仅依赖 `go-qrcode` 与 `golang.org/x/image` 做二维码和图片合成），要求 Go 1.26+。

### 3. 注册到 MCP 客户端

```bash
# 在目标工程目录下执行，把 arena-mcp 写入客户端配置（写前自动备份）
arena install --client claude-code   # 或 codex / cursor / trae
```

`ARENA_API_KEY` 已设置时会一并写入客户端配置的 env；未设置会提示先申请。配置文件含 Key 明文，权限按 0600 写入。

### 4. 开始开发

在 MCP 客户端里处理第一条需求前先调用 `arena.route`，由它判断并主动向用户声明意图分支：

- `game_software`（街机游戏软件开发）：先与用户明确并确认游戏内容基线（玩法/控制/数值/内容清单）与硬参数，再按顺序调用 `arena.rules` → `arena.init` → 规格/资源同步 → 素材生成与拉取 → 编码 → `arena.check` → `arena.build` → `arena.preview`；完整工作流与工程规范见 `arena.init` 生成的 `SKILL.md` 与 `AGENTS.md`。
- `arcade_hardware`（街机机台结构与硬件设计）：调用 `arena.hardware_init` 登记 `hardware` 项目，并写入**硬件设计流程 Skill**（`SKILL.md` 已存在时写入 `.game-arena/HARDWARE_SKILL.md`）与初始 `.game-arena/spec.json`；按该 Skill 推进概念图/效果图、3D 参考、构型设计门禁（`embodiment.json` + 包络回读证据）、本地 UG/SolidWorks 参数化建模（阶段 B–D 证据）、多角度评审、工程图/打样与 `arena.share_model` Web 3D 分享；机台装饰/印刷设计（LOGO/顶灯装饰画/外壳丝印画/控台美术图/贴画/标识/铭牌/包装等，产出 `deco_regions.json`、刀模、设计稿、印刷文件与 BOM）独立于结构设计流程，获取必要设计前置条件后即可由设计师/agent 并行开展。**不要调用 `arena.rules` / `arena.init` / `arena.check` / `arena.build`**。
- `mixed`：先拆分「游戏软件」与「机台硬件」两条交付边界，再分别进入对应 Skill；`unknown`：先向用户确认分支，不得猜测后直接产出。

## MCP 工具面（25 项）

### 分支路由与硬件设计

| 工具 | 说明 |
|---|---|
| `arena.route` | 加载 toolkit 后处理第一条需求时先调用：判断并主动向用户声明意图分支（`game_software` 游戏软件开发 / `arcade_hardware` 机台结构与硬件设计 / `mixed` / `unknown`），返回分支声明模板、对应 Skill 与禁止动作；未声明分支前不调用初始化或开始产出 |
| `arena.hardware_init` | 硬件设计分支专用：云端登记 `hardware` 项目并写入硬件设计流程 Skill（`SKILL.md`，已存在则写 `.game-arena/HARDWARE_SKILL.md`，含机台装饰/印刷设计流程）、初始 `.game-arena/spec.json` 与同步状态；不走 Godot 脚手架 |
| `arena.share_model` | 把本地 `.glb` 与离线 WebGL 查看页打成分享包，登记 `kind=model` 分享并返回网页查看链接；用机台概念/效果图生成推广海报并绑定分享（消耗账号积分一次，需 `assets:generate` 作用域） |

### 规则与规格

| 工具 | 说明 |
|---|---|
| `arena.rules` | 拉取平台规则束并写入本地 24 小时缓存，离线可用 |
| `arena.init` | 初始化本地 Godot 工程脚手架并登记云端项目，取 `project_id` |
| `arena.spec_get` / `arena.spec_push` | 拉取 / 推送规格书（`.game-arena/spec.json`），哈希乐观并发 |
| `arena.resources_derive` | 按已确认规格与规则束在本地派生资源表基线 |
| `arena.resources_get` / `arena.resources_push` | 拉取 / 推送资源表（按 role upsert） |

### 素材

| 工具 | 说明 |
|---|---|
| `arena.assets_models` | 查询某能力当前可用的模型类型（只返回类型标签如高模/低模，不暴露具体模型名），供用户选择后通过 `model_type` 传参 |
| `arena.assets_generate` | 云端生成素材，9 项能力：`text_to_image`、`image_to_image`、`text_to_video`、`image_to_animation`、`animation_to_sprite`、`image_to_model`、`image_cutout`、`text_to_music`、`text_to_speech`；存在多种模型类型时配合 `arena.assets_models` 与 `model_type` 使用 |
| `arena.assets_status` | 查询生成任务状态（同 `arena.jobs_status`） |
| `arena.assets_pull` | 拉取云端素材进 `assets/<role>/` 并刷新 `manifest.json`（云端仅保留 3 天，生成后立即拉取） |
| `arena.assets_push` | 登记本地素材元数据与哈希（本体留本地），音效须带 license |
| `arena.assets_upload` | 上传本地文件字节成为正式资产，返回 `asset_id` 供后处理引用 |
| `arena.assets_sfx_find` | 返回短音效联网选型指引（CC0 优先、登记字段清单） |

角色动作标准链路：角色定妆图 → `image_to_animation` 生成动作视频 → `animation_to_sprite` 转 sprite 序列，每个动作段各走一遍；只交静态图视为动作未完成。

### 验收、构建与试玩

| 工具 | 说明 |
|---|---|
| `arena.check` | 本地机器验收（目录结构、串口初始化、素材清单、规格一致性等），长任务返回 `job_id` |
| `arena.jobs_status` | 按 `job_id` 查询长任务状态/进度/结果/错误 |
| `arena.build` | 多目标导出：`web` / `android` / `arcade` / `windows` / `macos` / `linux` |
| `arena.preview` | 拉起已构建的本机版本（native）或托管 Web 产物（`mode=web`） |
| `arena.preview_stop` | 停止预览会话 |
| `arena.aar_fetch` | 按 Godot 版本从云端拉取桥接 AAR 并装配到 `addons/game_arena_bridge/`，Android 真机构建前必做 |
| `arena.share_web` | Web 构建 → 打包 → 预签名直传 → 确认生效 → 用游戏主题图生成推广海报（二维码+街机工坊信息）并保存 OSS；生成海报消耗账号积分一次，后续分享复用已存海报不再计费 |
| `arena.update` | 按受管清单刷新平台文件到当前二进制内嵌模板版本（用户改过的文件跳过并记冲突） |

## CLI 子命令

```bash
arena mcp                      # 以 stdio 启动 MCP 服务
arena check [project_root]     # 本地验收，轮询到终态；未全过时退出码非零
arena build [project_root]     # 构建（可用 ARENA_CLI_TARGETS=windows,web 指定目标）
arena rules | init | hardware-init | share-model | share | update [k=v ...]
arena install --client <claude-code|codex|cursor|trae> [--bin <arena-mcp 路径>]
arena version
```

## 环境变量

| 变量 | 说明 |
|---|---|
| `ARENA_API_KEY` | 平台 API Key（`ak_` 前缀）。缺失时云端调用返回 `unauthorized`；本地能力（check/build/preview/脚手架）不依赖 |
| `ARENA_GATEWAY_URL` | 覆盖云端网关地址，缺省 `https://gf.ccar.fun`（自托管/本地联调用） |
| `ARENA_PROJECT_ROOT` | 默认工程根目录，缺省为 MCP Server 工作目录 |
| `ARENA_CLI_TARGETS` | CLI `build` 的构建目标，逗号分隔 |
| `ARENA_CODEX_CONFIG` | 覆盖 Codex 配置文件路径，缺省 `~/.codex/config.toml` |

## 目录结构

```
cmd/arena/          调试 CLI 入口
cmd/arena-mcp/      MCP stdio 服务入口
internal/
  mcpserver/        MCP 协议、工具定义与实现
  client/           云端 HTTP 客户端（网关 + API Key）
  scaffold/         工程脚手架生成与受管文件更新
  localcheck/       本地机器验收
  localbuild/       多目标导出（含 Android）
  jobs/             长任务句柄与状态
  assetsync/        素材拉取/登记/上传
  aarfetch/         桥接 AAR 版本矩阵拉取与装配
  godotenv/         Godot 环境探测与 Android 模板
  install/          MCP 客户端配置写入
  canonical/        规格/资源规范化与哈希
  apierr/           云端错误码映射
  testfake/         测试替身
templates/          注入到用户工程的模板（AGENTS.md、SKILL.md、HARDWARE_SKILL.md 硬件设计流程 Skill、串口/云隧道骨架、导出预设）
```

## 生成到用户工程里的东西

`arena.init` 会在目标工程生成：`project.godot`、`AGENTS.md`、`SKILL.md`、`export_presets.cfg`、`.gitignore`、`scripts/serial_bridge.gd`（autoload `GameArenaSerial`）、`scripts/virtual_mcu.gd`、`scripts/cloud_tunnel.gd`（autoload `GameArenaCloudTunnel`）、`scripts/serial_config.json` / `scripts/cloud_tunnel_config.json`（按模块开关）、`scenes/main.tscn` 与 `.game-arena/` 工作目录。`assets/manifest.json` 在首次 `arena.assets_pull` 时生成。

硬件设计分支由 `arena.hardware_init` 在目标工程生成：硬件设计流程 Skill（`SKILL.md`，已存在则写 `.game-arena/HARDWARE_SKILL.md`）、初始 `.game-arena/spec.json` 与 `.game-arena/sync-state.json`；不生成 Godot 工程文件。

这些平台文件是**冻结契约**：只调用不改签名，扩展时新建脚本包裹；`arena.update` 负责在工具升级后刷新未被用户改动的平台文件。

## 开发

```bash
go test ./...
go vet ./...
```

修改 `templates/` 下的模板后，需重新构建二进制，模板通过 `go:embed` 打进 `arena` / `arena-mcp`。

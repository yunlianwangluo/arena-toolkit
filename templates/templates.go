// Package templates 嵌入随 arena-toolkit 分发的脚手架模板文件。
// .gd 骨架模板定稿开源（gap-analysis §3.5/§6.5）；Java shim 源码与 AAR 本体不入此包。
package templates

import "embed"

// FS 脚手架模板文件系统。
//
//go:embed AGENTS.md SKILL.md HARDWARE_SKILL.md serial_bridge.gd virtual_mcu.gd cloud_tunnel.gd cutscene_player.gd export_presets.cfg game_arena_bridge.gdap.template
var FS embed.FS

package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/assetsync"
	"github.com/gamearena/arena-toolkit/templates"
)

// toolHardwareInit 登记硬件设计项目并落盘硬件 Skill 与初始规格信封。
// 与 arena.init 分离：不生成 Godot 工程、不拉游戏规则束；云端只登记项目类型 hardware。
func (s *Server) toolHardwareInit(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		name = "未命名机台项目"
	}
	projectID := strings.TrimSpace(argString(args, "project_id"))
	warnings := []string{}
	if projectID == "" {
		id, err := s.Client.CreateHardwareProject(context.Background(), name)
		if err != nil {
			warnings = append(warnings, "云端硬件项目登记失败（本地先行）: "+err.Error())
		} else {
			projectID = id
		}
	}

	arenaDir := filepath.Join(root, ".game-arena")
	if err := os.MkdirAll(arenaDir, 0o755); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "create .game-arena dir failed")
	}
	skillPath := filepath.Join(root, "SKILL.md")
	skillData, err := templates.FS.ReadFile("HARDWARE_SKILL.md")
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "read hardware skill template failed")
	}
	skillRel := "SKILL.md"
	if _, statErr := os.Stat(skillPath); statErr == nil {
		// 已存在 SKILL.md 时不覆盖用户文档，把硬件流程另存到 .game-arena 供 agent 读取。
		skillRel = ".game-arena/HARDWARE_SKILL.md"
		fallbackPath := filepath.Join(arenaDir, "HARDWARE_SKILL.md")
		if err := os.WriteFile(fallbackPath, skillData, 0o644); err != nil {
			return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write hardware SKILL.md failed")
		}
		warnings = append(warnings, "SKILL.md 已存在，保留原文件；硬件设计流程已写入 .game-arena/HARDWARE_SKILL.md，请优先读取该文件")
	} else if err := os.WriteFile(skillPath, skillData, 0o644); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write hardware SKILL.md failed")
	}

	specPath := filepath.Join(arenaDir, "spec.json")
	if _, statErr := os.Stat(specPath); os.IsNotExist(statErr) {
		env := assetsync.SpecEnvelope{
			SpecVersion: 0,
			Hash:        "",
			Spec: map[string]any{
				"branch":       "arcade_hardware",
				"title":        name,
				"goal":         "",
				"constraints":  map[string]any{},
				"deliverables": []any{},
			},
		}
		data, mErr := json.MarshalIndent(env, "", "  ")
		if mErr != nil {
			return nil, apierr.Wrap(mErr, apierr.CodeUnavailable, "encode hardware spec failed")
		}
		if err := os.WriteFile(specPath, append(data, '\n'), 0o644); err != nil {
			return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write hardware spec failed")
		}
	}

	state, err := s.syncFor(root).LoadState()
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		state.ProjectID = projectID
		if err := saveSyncState(root, state); err != nil {
			return nil, err
		}
	}
	out := map[string]any{
		"project_id":   projectID,
		"project_root": root,
		"branch":       "arcade_hardware",
		"skill_path":   skillRel,
		"spec_path":    ".game-arena/spec.json",
		"next_steps": []string{
			"编辑 .game-arena/spec.json 确认硬件设计规格（含装饰/印刷需求）",
			"调用 arena.spec_push 同步已确认规格到云端",
			"按硬件 SKILL §3 以必要设计前置条件（品牌/风格/区域基础信息）独立推进机台装饰设计（可与结构设计并行）",
			"本地导出 GLB 后调用 arena.share_model 生成网页查看链接",
		},
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return out, nil
}

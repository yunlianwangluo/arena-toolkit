package localcheck

import (
	"os"
	"path/filepath"
	"strings"
)

// layoutRootFiles 允许直接放在 scripts/、scenes/、assets/ 根下的平台受管文件；
// 其余用户文件必须进按职责/角色命名的子目录（AGENTS.md §2）。
var layoutRootFiles = []struct {
	Dir   string
	Allow map[string]bool
}{
	{"scripts", map[string]bool{
		"serial_bridge.gd": true, "virtual_mcu.gd": true, "cloud_tunnel.gd": true,
		"serial_config.json": true, "cloud_tunnel_config.json": true,
	}},
	{"scenes", map[string]bool{"main.tscn": true}},
	{"assets", map[string]bool{"manifest.json": true}},
}

// checkProjectLayout 强制工程目录结构（AGENTS.md §2）：脚本进 scripts/、场景进 scenes/、
// 素材进 assets/，且三个目录内部按职责/角色分子目录；根目录只允许平台受管文件与入口场景。
func checkProjectLayout(projectDir string) Check {
	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return Check{ID: "project_layout", Passed: false, Detail: "无法读取工程根目录"}
	}
	entryScene := ""
	if data, err := os.ReadFile(filepath.Join(projectDir, "project.godot")); err == nil {
		entryScene = filepath.Base(mainScenePath(string(data)))
	}
	var violations []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		switch strings.ToLower(filepath.Ext(name)) {
		case ".gd":
			violations = append(violations, name+" 应放 scripts/")
		case ".tscn":
			if name != entryScene {
				violations = append(violations, name+" 应放 scenes/")
			}
		case ".png", ".jpg", ".jpeg", ".webp", ".svg", ".ogg", ".wav", ".mp3", ".mp4", ".glb", ".gltf":
			violations = append(violations, name+" 应放 assets/")
		}
	}
	for _, dir := range []string{"scripts", "scenes", "assets"} {
		if info, err := os.Stat(filepath.Join(projectDir, dir)); err != nil || !info.IsDir() {
			violations = append(violations, "缺少目录 "+dir+"/")
		}
	}
	for _, rule := range layoutRootFiles {
		children, err := os.ReadDir(filepath.Join(projectDir, rule.Dir))
		if err != nil {
			continue // 目录缺失已在上方记违规
		}
		for _, child := range children {
			name := child.Name()
			// 隐藏文件（.gitkeep 等）与 Godot 生成的 .uid/.import 边车不参与子目录判定。
			if child.IsDir() || rule.Allow[name] || strings.HasPrefix(name, ".") {
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if ext == ".uid" || ext == ".import" {
				continue
			}
			violations = append(violations, rule.Dir+"/"+name+" 应放 "+rule.Dir+"/<子目录>/")
		}
	}
	if len(violations) > 0 {
		return Check{ID: "project_layout", Passed: false, Detail: "工程结构不合规：" + strings.Join(violations, "；")}
	}
	return Check{ID: "project_layout", Passed: true, Detail: "目录结构合规：scripts/ scenes/ assets/ 均按子目录管理"}
}

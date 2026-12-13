package localcheck

import (
	"os"
	"path/filepath"
	"strconv"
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

// maxDirectFilesPerDir 同一目录直下用户脚本/场景文件上限（AGENTS.md §2 二级分夹①）：
// 超过即须按职责再分子目录，禁止一个一级夹平铺成杂物间。
const maxDirectFilesPerDir = 8

// uiNameMarkers 文件名含以下任一标记即判为 UI 类文件（AGENTS.md §2 二级分夹②：
// UI 与非 UI 不得混放同一目录，UI 脚本/场景应单独进 ui/ 子夹）。
var uiNameMarkers = []string{"hud", "menu", "panel", "screen", "result", "dialog", "popup", "toast", "loading"}

// checkProjectLayout 强制工程目录结构（AGENTS.md §2）：脚本进 scripts/、场景进 scenes/、
// 素材进 assets/，且三个目录内部按职责/角色分子目录；根目录只允许平台受管文件与入口场景；
// 一级子夹内再按职责二级分夹（直下文件数上限 + UI 不混放）。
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
	violations = append(violations, checkSubdirGrouping(projectDir)...)
	if len(violations) > 0 {
		return Check{ID: "project_layout", Passed: false, Detail: "工程结构不合规：" + strings.Join(violations, "；")}
	}
	return Check{ID: "project_layout", Passed: true, Detail: "目录结构合规：scripts/ scenes/ assets/ 均按子目录管理"}
}

// checkSubdirGrouping 二级分夹强制（AGENTS.md §2）：遍历 scripts/ 与 scenes/ 下每个子目录，
// 直下用户文件超过上限、或 UI 类与非 UI 类混放时逐条记违规（根目录本身由 layoutRootFiles 管辖，不重复判定）。
func checkSubdirGrouping(projectDir string) []string {
	var violations []string
	for _, dir := range []string{"scripts", "scenes"} {
		root := filepath.Join(projectDir, dir)
		ext := ".gd"
		if dir == "scenes" {
			ext = ".tscn"
		}
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return nil
			}
			if path == root {
				return nil
			}
			children, err := os.ReadDir(path)
			if err != nil {
				return nil
			}
			var direct []string
			var uiFile string
			hasNonUI := false
			for _, child := range children {
				name := child.Name()
				// 子目录与隐藏/边车文件不计入直下文件数。
				if child.IsDir() || strings.HasPrefix(name, ".") {
					continue
				}
				if strings.ToLower(filepath.Ext(name)) != ext {
					continue
				}
				direct = append(direct, name)
				if isUIFileName(name) {
					if uiFile == "" {
						uiFile = name
					}
				} else {
					hasNonUI = true
				}
			}
			rel, relErr := filepath.Rel(projectDir, path)
			if relErr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if len(direct) > maxDirectFilesPerDir {
				violations = append(violations, rel+"/ 直下 "+ext+" 文件 "+strconv.Itoa(len(direct))+" 个超过上限 "+strconv.Itoa(maxDirectFilesPerDir)+"，应按职责再分子目录（如 core/ gameplay/ presentation/ ui/ data/）")
			}
			if uiFile != "" && hasNonUI {
				violations = append(violations, rel+"/ 混放 UI 与非 UI 文件（如 "+uiFile+"），UI 文件应单独放 ui/ 子目录")
			}
			return nil
		})
	}
	return violations
}

func isUIFileName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range uiNameMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

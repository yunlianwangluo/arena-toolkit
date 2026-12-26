package mcpserver_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/canonical"
)

func validGLB() []byte {
	// GLB 12 字节头：magic "glTF" + version 2 + length 12。
	return []byte{'g', 'l', 'T', 'F', 2, 0, 0, 0, 12, 0, 0, 0}
}

func TestHardwareInitCreatesHardwareProjectAndFiles(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "hardware-project")
	out := callOK(t, srv, "arena.hardware_init", map[string]any{
		"project_root": root,
		"name":         "街机机台结构",
	})
	if fc.lastProjectType != "hardware" {
		t.Fatalf("cloud project_type = %q, want hardware", fc.lastProjectType)
	}
	if out["project_id"] != "p1" || out["branch"] != "arcade_hardware" {
		t.Fatalf("hardware_init output = %v", out)
	}

	skill, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil {
		t.Fatalf("read hardware SKILL.md: %v", err)
	}
	if !strings.Contains(string(skill), "街机机台结构与硬件设计") || !strings.Contains(string(skill), "arena.hardware_init") {
		t.Fatalf("hardware SKILL.md content unexpected: %s", skill)
	}
	for _, keyword := range []string{"机台装饰设计", "顶灯装饰画", "丝印", "控台美术图", "deco_regions.json", "style_direction", "可选风格依据", "仅有产品名称", "美术字", "平行工作流", "必要设计前置条件", "与用户沟通口径", "内部参数名", "方案稿交付物", "logo_lockup", "不得只交合成预览", "默认不生成、不主动做", "参数约束", "平台 AI 绘图接口", "logo_wordmark_art", "字形变形"} {
		if !strings.Contains(string(skill), keyword) {
			t.Fatalf("hardware SKILL.md missing decoration design content %q", keyword)
		}
	}

	specData, err := os.ReadFile(filepath.Join(root, ".game-arena", "spec.json"))
	if err != nil {
		t.Fatalf("read hardware spec.json: %v", err)
	}
	specText := string(specData)
	if !strings.Contains(specText, `"branch": "arcade_hardware"`) || !strings.Contains(specText, `"title": "街机机台结构"`) {
		t.Fatalf("hardware spec.json content unexpected: %s", specText)
	}

	stateData, err := os.ReadFile(filepath.Join(root, ".game-arena", "sync-state.json"))
	if err != nil {
		t.Fatalf("read sync-state.json: %v", err)
	}
	if !strings.Contains(string(stateData), `"project_id": "p1"`) {
		t.Fatalf("sync-state.json missing project_id: %s", stateData)
	}
}

func TestHardwareInitPreservesExistingSkill(t *testing.T) {
	srv, _ := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := t.TempDir()
	existing := "# 自定义 SKILL\n"
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	out := callOK(t, srv, "arena.hardware_init", map[string]any{
		"project_root": root,
		"project_id":   "p_existing",
		"name":         "机台",
	})
	skill, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(skill) != existing {
		t.Fatalf("existing SKILL.md was overwritten: %q", skill)
	}
	if out["skill_path"] != ".game-arena/HARDWARE_SKILL.md" {
		t.Fatalf("fallback skill_path = %v", out["skill_path"])
	}
	fallback, err := os.ReadFile(filepath.Join(root, ".game-arena", "HARDWARE_SKILL.md"))
	if err != nil || !strings.Contains(string(fallback), "街机机台结构与硬件设计") {
		t.Fatalf("fallback hardware skill missing: err=%v content=%s", err, fallback)
	}
	joined := strings.Join(stringSliceOf(out["warnings"]), "|")
	if !strings.Contains(joined, "SKILL.md 已存在") {
		t.Fatalf("expected preserve warning, got %v", out["warnings"])
	}
}

func TestHardwareSpecPushSkipsGameConfigs(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "hardware-project")
	callOK(t, srv, "arena.hardware_init", map[string]any{
		"project_root": root,
		"project_id":   "p1",
		"name":         "街机机台",
	})
	specHash, err := canonical.HashValue(canonical.StripDeployHardware(fc.spec))
	if err != nil {
		t.Fatal(err)
	}
	arenaDir := filepath.Join(root, ".game-arena")
	state, _ := json.Marshal(map[string]any{
		"project_id":   "p1",
		"spec_version": fc.specVersion,
		"spec_hash":    specHash,
	})
	if err := os.WriteFile(filepath.Join(arenaDir, "sync-state.json"), state, 0o644); err != nil {
		t.Fatal(err)
	}
	envelope, _ := json.Marshal(map[string]any{
		"spec_version": 0,
		"hash":         "",
		"spec": map[string]any{
			"title": "街机机台外壳",
			"hardware": map[string]any{
				"serial": map[string]any{"port": "ttyS0", "baud_rate": 115200},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(arenaDir, "spec.json"), envelope, 0o644); err != nil {
		t.Fatal(err)
	}

	out := callOK(t, srv, "arena.spec_push", map[string]any{"project_root": root})
	if out["spec_version"] != float64(fc.specVersion) || fc.shareKind != "" {
		t.Fatalf("hardware spec_push output=%v cloud_version=%d", out, fc.specVersion)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "serial_config.json")); !os.IsNotExist(err) {
		t.Fatalf("hardware spec_push must not write game serial config, stat err=%v", err)
	}
}

func TestShareModelPackagesViewerAndGLB(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "model-project")
	arenaDir := filepath.Join(root, ".game-arena")
	if err := os.MkdirAll(filepath.Join(arenaDir, "hardware"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arenaDir, "sync-state.json"),
		[]byte(`{"project_id":"p1","spec_version":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	glb := validGLB()
	modelPath := filepath.Join(arenaDir, "hardware", "model.glb")
	if err := os.WriteFile(modelPath, glb, 0o644); err != nil {
		t.Fatal(err)
	}
	// 机台效果图作为模型分享海报的主题图输入。
	refsDir := filepath.Join(arenaDir, "hardware", "refs")
	if err := os.MkdirAll(refsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refsDir, "concept_render.png"), testPosterBasePNG(t), 0o644); err != nil {
		t.Fatal(err)
	}

	out := callOK(t, srv, "arena.share_model", map[string]any{
		"project_root": root,
		"model_path":   ".game-arena/hardware/model.glb",
		"title":        "街机外壳",
	})
	if out["kind"] != "model" || out["share_url"] == "" || out["share_id"] != "share1" {
		t.Fatalf("share_model output unexpected: %v", out)
	}
	if out["poster_asset_id"] != "poster-asset-1" || fc.boundPosterAsset != "poster-asset-1" {
		t.Fatalf("model poster not generated/bound: out=%v bound=%q", out, fc.boundPosterAsset)
	}
	if out["poster_error"] != nil {
		t.Fatalf("unexpected poster_error: %v", out["poster_error"])
	}
	if posterPath, _ := out["poster_path"].(string); posterPath == "" {
		t.Fatalf("missing poster_path: %v", out)
	}
	if fc.shareKind != "model" || fc.shareSpecVersion != 3 {
		t.Fatalf("cloud share request kind=%q spec_version=%d", fc.shareKind, fc.shareSpecVersion)
	}
	if sha, _ := out["zip_sha256"].(string); sha == "" || sha != fc.shareSHA {
		t.Fatalf("zip_sha256 mismatch: out=%v cloud=%q", out["zip_sha256"], fc.shareSHA)
	}

	zr, err := zip.NewReader(bytes.NewReader(fc.uploadBody), int64(len(fc.uploadBody)))
	if err != nil {
		t.Fatalf("uploaded package is not a valid zip: %v", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = data
	}
	index, ok := files["index.html"]
	if !ok {
		t.Fatalf("package missing index.html, entries: %v", files)
	}
	if strings.Contains(string(index), "__TITLE__") || !strings.Contains(string(index), "街机外壳") || !strings.Contains(string(index), "model.glb") {
		t.Fatalf("viewer index.html unexpected: %s", index)
	}
	model, ok := files["model.glb"]
	if !ok {
		t.Fatalf("package missing model.glb, entries: %v", files)
	}
	if !bytes.Equal(model, glb) {
		t.Fatalf("packaged model.glb differs from source")
	}
}

// 无主题图时海报失败不阻断模型分享链接，输出 poster_error 且不绑定海报。
func TestShareModelPosterFailureDoesNotBlockShare(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "model-project")
	arenaDir := filepath.Join(root, ".game-arena")
	if err := os.MkdirAll(filepath.Join(arenaDir, "hardware"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arenaDir, "sync-state.json"),
		[]byte(`{"project_id":"p1","spec_version":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arenaDir, "hardware", "model.glb"), validGLB(), 0o644); err != nil {
		t.Fatal(err)
	}

	out := callOK(t, srv, "arena.share_model", map[string]any{
		"project_root": root,
		"model_path":   ".game-arena/hardware/model.glb",
		"title":        "街机外壳",
	})
	if out["share_url"] == "" || out["share_id"] != "share1" {
		t.Fatalf("share link should survive poster failure: %v", out)
	}
	if msg, _ := out["poster_error"].(string); msg == "" {
		t.Fatalf("expected poster_error when no theme image: %v", out)
	}
	if fc.boundPosterAsset != "" {
		t.Fatalf("no poster should be bound: %q", fc.boundPosterAsset)
	}
}

func TestShareModelValidation(t *testing.T) {
	srv, _ := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "model-project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.CallTool("arena.share_model", map[string]any{"project_root": root}); err == nil {
		t.Fatal("expected error for missing model_path")
	}

	stlPath := filepath.Join(root, "model.stl")
	if err := os.WriteFile(stlPath, []byte("solid mesh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.CallTool("arena.share_model", map[string]any{"project_root": root, "model_path": "model.stl"}); err == nil {
		t.Fatal("expected error for non-glb model")
	}

	badGLB := filepath.Join(root, "bad.glb")
	if err := os.WriteFile(badGLB, []byte("not-a-glb-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.CallTool("arena.share_model", map[string]any{"project_root": root, "model_path": "bad.glb"}); err == nil {
		t.Fatal("expected error for invalid GLB header")
	}

	goodGLB := filepath.Join(root, "model.glb")
	if err := os.WriteFile(goodGLB, validGLB(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.CallTool("arena.share_model", map[string]any{"project_root": root, "model_path": "model.glb"}); err == nil {
		t.Fatal("expected error when project is not registered")
	}
}

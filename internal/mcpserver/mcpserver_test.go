package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/client"
	"github.com/gamearena/arena-toolkit/internal/localbuild"
	"github.com/gamearena/arena-toolkit/internal/mcpserver"
	"github.com/gamearena/arena-toolkit/internal/testfake"
)

// fakeCloud 模拟网关+game/asset 服务的契约端点（与 client 的线格式一一对应）。
type fakeCloud struct {
	specVersion      int
	spec             map[string]any
	items            []any
	shareSHA         string
	shareKind        string
	shareSpecVersion int
	lastProjectType  string
	uploadSHA        string
	uploadSize       int64
	uploadBody       []byte
	boundPosterAsset string
	lastTaskPayload  map[string]any
}

func newFakeCloud(t *testing.T) (*httptest.Server, *fakeCloud) {
	t.Helper()
	spec := map[string]any{
		"title": "测试游戏", "goal": "街机测试", "template": "益智消除类",
		"gameplay.core_loop":       "交换匹配",
		"gameplay.controls":        []any{"触摸"},
		"gameplay.session_seconds": float64(60),
		"presentation.orientation": "landscape",
		"presentation.art_style":   "像素风",
		"scoring.coin_per_play":    float64(1),
		"modules":                  map[string]any{"local_serial": true, "cloud_tunnel": false},
		"hardware":                 map[string]any{"serial": map[string]any{"port": "ttyS0", "baud_rate": float64(115200)}},
	}
	fc := &fakeCloud{
		specVersion: 1,
		spec:        spec,
		items: []any{map[string]any{
			"role": "sfx", "name": "音效", "category": "audio", "asset_type": "audio",
			"capability": "", "manual": true, "params_json": "{}",
			"status": "CONFIRMED", "asset_id": "a1", "asset_version_id": "v1", "order": 0,
		}},
	}
	posterBasePNG := testPosterBasePNG(t)
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	authed := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer ak_test" {
				write(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "unauthorized", "message": "bad key"}})
				return
			}
			handler(w, r)
		}
	}
	mux.HandleFunc("POST /api/game/projects", authed(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name        string `json:"name"`
			ProjectType string `json:"project_type"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		fc.lastProjectType = req.ProjectType
		write(w, http.StatusCreated, map[string]any{"id": "p1"})
	}))
	mux.HandleFunc("GET /api/game/projects/p1/spec", authed(func(w http.ResponseWriter, r *http.Request) {
		specJSON, _ := json.Marshal(fc.spec)
		write(w, http.StatusOK, map[string]any{"id": "spec1", "version": fc.specVersion, "spec_json": string(specJSON)})
	}))
	mux.HandleFunc("POST /api/game/projects/p1/spec-sync", authed(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BaseVersion int            `json:"base_version"`
			BaseHash    string         `json:"base_hash"`
			Spec        map[string]any `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		currentHash, _ := canonical.HashValue(canonical.StripDeployHardware(fc.spec))
		if req.BaseVersion != fc.specVersion || req.BaseHash != currentHash {
			write(w, http.StatusConflict, map[string]any{
				"error":           map[string]string{"code": "conflict", "message": "stale"},
				"current_version": fc.specVersion,
				"current_hash":    currentHash,
			})
			return
		}
		fc.spec = req.Spec
		fc.specVersion++
		newHash, _ := canonical.HashValue(canonical.StripDeployHardware(fc.spec))
		write(w, http.StatusOK, map[string]any{"spec_version": fc.specVersion, "hash": newHash})
	}))
	mux.HandleFunc("GET /api/game/projects/p1/resources", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{"items": fc.items, "spec_version": fc.specVersion})
	}))
	mux.HandleFunc("POST /api/game/projects/p1/resources/sync", authed(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Items []any `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		hash, _ := canonical.HashValue(req.Items)
		write(w, http.StatusOK, map[string]any{"hash": hash, "items": req.Items})
	}))
	mux.HandleFunc("POST /api/game/projects/p1/shares", authed(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SpecVersion int    `json:"spec_version"`
			Kind        string `json:"kind"`
			ZipSHA256   string `json:"zip_sha256"`
			ZipSize     int64  `json:"zip_size"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		fc.shareSHA = req.ZipSHA256
		fc.shareKind = req.Kind
		fc.shareSpecVersion = req.SpecVersion
		write(w, http.StatusCreated, map[string]any{
			"share_id": "share1", "state": "PENDING",
			"upload_url":        "http://" + r.Host + "/shares/upload/share1?expires=1&token=x",
			"upload_expires_at": "2030-01-01T00:00:00Z",
			"expires_at":        "2030-01-08T00:00:00Z",
		})
	}))
	mux.HandleFunc("PUT /shares/upload/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fc.uploadSize = int64(len(body))
		fc.uploadSHA = canonical.HashFileBytes(body)
		fc.uploadBody = body
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("POST /api/game/projects/p1/shares/share1/confirm", authed(func(w http.ResponseWriter, r *http.Request) {
		if fc.uploadSHA != fc.shareSHA {
			write(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_argument", "message": "sha mismatch"}})
			return
		}
		write(w, http.StatusOK, map[string]any{
			"share_id": "share1", "state": "ACTIVE",
			"share_url":  "http://play.local/shares/share1/?expires=1&token=y",
			"expires_at": "2030-01-08T00:00:00Z",
		})
	}))
	// 规则束同时供本地资源派生取模板必备角色（服务端派生已随托管链下线）。
	mux.HandleFunc("GET /api/game/toolkit/rules", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{
			"schema_version": "toolkit-rules/v1",
			"templates": []any{map[string]any{
				"name": "益智消除类", "enabled": true, "custom": false,
				"resources": []any{
					map[string]any{"role": "tile", "category": "art", "asset_type": "image", "capability": "text_to_image", "hint": "可消除的方块图案", "manual": false},
					map[string]any{"role": "scene", "category": "art", "asset_type": "image", "capability": "text_to_image", "hint": "关卡背景", "manual": false},
					map[string]any{"role": "sfx", "category": "audio", "asset_type": "audio", "capability": "", "hint": "音效", "manual": true},
				},
			}},
		})
	}))
	mux.HandleFunc("GET /api/game/toolkit/aar", authed(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("godot") != "4.5.1" {
			write(w, http.StatusOK, map[string]any{"entries": []any{}})
			return
		}
		write(w, http.StatusOK, map[string]any{"entries": []map[string]any{{
			"godot_version": "4.5.1", "aar_version": "1.0.0",
			"sha256":       canonical.HashFileBytes([]byte("fake-aar")),
			"download_url": "/files/bridge.aar",
		}}})
	}))
	mux.HandleFunc("GET /api/assets/a1/download", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{"url": "/files/a1.bin"})
	}))
	mux.HandleFunc("GET /files/a1.bin", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("asset-bytes"))
	})
	mux.HandleFunc("GET /files/bridge.aar", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-aar"))
	})
	mux.HandleFunc("GET /api/tasks/models", authed(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("capability") != "image_to_model" {
			write(w, http.StatusOK, map[string]any{"items": []any{}})
			return
		}
		write(w, http.StatusOK, map[string]any{"items": []any{
			map[string]any{"provider": "tokenhub", "model": "hy-3d-3.6", "model_type": "高模"},
			map[string]any{"provider": "tokenhub", "model": "hy-3d-3.6-flash", "model_type": "高模极速版"},
			map[string]any{"provider": "tokenhub", "model": "hy-3d-polygen-image-3.0", "model_type": "低模"},
		}})
	}))
	mux.HandleFunc("POST /api/tasks", authed(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			write(w, http.StatusBadRequest, map[string]any{"error": "bad request"})
			return
		}
		fc.lastTaskPayload = payload
		write(w, http.StatusCreated, map[string]any{"id": "task1"})
	}))
	mux.HandleFunc("GET /api/tasks/task1", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{
			"status": "SUCCEEDED", "progress": 100,
			"outputs": []any{
				map[string]any{"asset_id": "generated-preview", "role": "preview", "sort_order": 0},
				map[string]any{"asset_id": "generated-poster", "role": "result", "sort_order": 0},
			},
		})
	}))
	mux.HandleFunc("POST /api/assets", authed(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			write(w, http.StatusBadRequest, map[string]any{"error": "bad request"})
			return
		}
		id := "theme-asset-1"
		if strings.Contains(payload.Name, "推广海报") {
			id = "poster-asset-1"
		}
		write(w, http.StatusCreated, map[string]any{
			"id": id, "type": "image", "name": payload.Name, "status": "DRAFT",
			"oss_key": "gamearena/deliver/d1/assets/" + id + ".png",
		})
	}))
	mux.HandleFunc("GET /api/uploads/authorize", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{
			"accessid": "akid", "host": "http://" + r.Host + "/oss",
			"policy": "p", "signature": "s", "dir": "gamearena/deliver/d1/assets",
		})
	}))
	mux.HandleFunc("POST /oss", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			http.Error(w, "read upload body failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/assets/{id}/confirm", authed(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		write(w, http.StatusOK, map[string]any{
			"id": id, "type": "image", "name": "uploaded", "status": "ACTIVE",
			"oss_key": "gamearena/deliver/d1/assets/" + id + ".png", "size": 1024, "mime_type": "image/png",
		})
	}))
	mux.HandleFunc("GET /api/assets/generated-poster/download", authed(func(w http.ResponseWriter, r *http.Request) {
		write(w, http.StatusOK, map[string]any{"url": "/files/generated-poster.png"})
	}))
	mux.HandleFunc("GET /files/generated-poster.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if _, err := w.Write(posterBasePNG); err != nil {
			return
		}
	})
	mux.HandleFunc("POST /api/game/projects/p1/shares/share1/poster", authed(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetID string `json:"asset_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			write(w, http.StatusBadRequest, map[string]any{"error": "bad request"})
			return
		}
		fc.boundPosterAsset = req.AssetID
		write(w, http.StatusOK, map[string]any{
			"share_id": "share1", "state": "ACTIVE", "poster_asset_id": req.AssetID,
		})
	}))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, fc
}

// testPosterBasePNG 构造 image_to_image 返回的竖版底图测试图。
func testPosterBasePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 48, 64))
	for y := 0; y < 64; y += 1 {
		for x := 0; x < 48; x += 1 {
			img.SetNRGBA(x, y, color.NRGBA{R: 80, G: 60, B: 140, A: 255})
		}
	}
	file, err := os.CreateTemp(t.TempDir(), "poster-base-*.png")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newTestServer(t *testing.T, root string) *mcpserver.Server {
	t.Helper()
	server, _ := newTestServerWithCloud(t, root)
	return server
}

func callOK(t *testing.T, srv *mcpserver.Server, tool string, args map[string]any) map[string]any {
	t.Helper()
	result, err := srv.CallTool(tool, args)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	obj, _ := result.(map[string]any)
	if obj == nil {
		data, _ := json.Marshal(result)
		var m map[string]any
		if json.Unmarshal(data, &m) == nil {
			obj = m
		}
	}
	if obj == nil {
		t.Fatalf("%s: unexpected result type %T", tool, result)
	}
	return obj
}

func stringSliceOf(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func pollJob(t *testing.T, srv *mcpserver.Server, root, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		job := callOK(t, srv, "arena.jobs_status", map[string]any{"job_id": jobID, "project_root": root})
		switch job["state"] {
		case "succeeded", "failed", "timeout":
			return job
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s not terminal", jobID)
	return nil
}

// setupProject 走完 init→spec_get→aar_fetch，返回可直接 check/build 的工程。
func setupProject(t *testing.T) (*mcpserver.Server, string) {
	t.Helper()
	testfake.SeedAndroidSourceZip(t)
	root := filepath.Join(t.TempDir(), "game")
	srv := newTestServer(t, filepath.Join(t.TempDir(), "server-root"))
	initOut := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root, "name": "测试游戏", "template": "益智消除类", "local_serial": true, "cloud_tunnel": false,
	})
	if initOut["project_id"] != "p1" {
		t.Fatalf("init project_id got %v", initOut["project_id"])
	}
	callOK(t, srv, "arena.spec_get", map[string]any{"project_root": root})
	aarOut := callOK(t, srv, "arena.aar_fetch", map[string]any{"project_root": root, "godot_version": "4.5.1"})
	if aarOut["assembled"] != true {
		t.Fatalf("aar_fetch not assembled: %v", aarOut)
	}
	return srv, root
}

func TestMCPStdioFlow(t *testing.T) {
	srv, root := setupProject(t)

	// 驱动真实 stdio 协议：initialize → tools/list → check（job）→ jobs_status。
	var in bytes.Buffer
	send := func(obj any) {
		data, _ := json.Marshal(obj)
		in.Write(append(data, '\n'))
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18"}})
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	send(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": map[string]any{
		"name": "arena.check", "arguments": map[string]any{"project_root": root},
	}})
	var out bytes.Buffer
	if err := srv.Run(strings.NewReader(in.String()), &out); err != nil {
		t.Fatalf("server run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses (notification has none), got %d:\n%s", len(lines), out.String())
	}
	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatal(err)
	}
	if initResp.Result.ProtocolVersion != "2025-06-18" {
		t.Fatalf("protocol version got %q", initResp.Result.ProtocolVersion)
	}
	if !strings.Contains(lines[1], "arena.check") || !strings.Contains(lines[1], "arena.build") {
		t.Fatalf("tools/list missing expected tools:\n%s", lines[1])
	}
	var checkResp struct {
		Result struct {
			StructuredContent struct {
				JobID string `json:"job_id"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &checkResp); err != nil {
		t.Fatal(err)
	}
	jobID := checkResp.Result.StructuredContent.JobID
	if jobID == "" {
		t.Fatalf("check did not return job_id:\n%s", lines[2])
	}
	job := pollJob(t, srv, root, jobID)
	if job["state"] != "succeeded" {
		t.Fatalf("check job not succeeded: %v", job)
	}
	result, _ := job["result"].(map[string]any)
	if result["passed"] != true {
		t.Fatalf("check result not passed: %v", result)
	}

	// Web 构建经 job 契约完成（含 receipt）。
	started := callOK(t, srv, "arena.build", map[string]any{"project_root": root, "targets": []any{"web"}})
	buildJob := pollJob(t, srv, root, started["job_id"].(string))
	if buildJob["state"] != "succeeded" {
		t.Fatalf("build job not succeeded: %v", buildJob)
	}
	buildResult, _ := buildJob["result"].(map[string]any)
	receipt, _ := buildResult["receipt"].(map[string]any)
	if receipt["tree_hash"] == nil || receipt["tree_hash"] == "" {
		t.Fatalf("build receipt missing tree_hash: %v", receipt)
	}
	receiptID, _ := receipt["receipt_id"].(string)
	if _, err := os.Stat(filepath.Join(root, ".game-arena", "receipts", receiptID+".json")); err != nil {
		t.Fatalf("receipt file missing: %v", err)
	}
}

func TestMCPAssetsFlow(t *testing.T) {
	srv, root := setupProject(t)

	derived := callOK(t, srv, "arena.resources_derive", map[string]any{"project_root": root})
	if items, _ := derived["items"].([]any); len(items) != 3 {
		t.Fatalf("local derive should build template baseline of 3 roles, got %v", derived["items"])
	}
	if _, err := os.Stat(filepath.Join(root, ".game-arena", "resources.json")); err != nil {
		t.Fatalf("derived resources.json missing: %v", err)
	}
	// 本地基线没有云端 asset_id，素材拉取前先拉云端资源表落盘。
	callOK(t, srv, "arena.resources_get", map[string]any{"project_root": root})
	callOK(t, srv, "arena.assets_pull", map[string]any{"project_root": root})
	data, err := os.ReadFile(filepath.Join(root, "assets", "sfx", "sfx.mp3"))
	if err != nil {
		t.Fatalf("pulled asset missing: %v", err)
	}
	if string(data) != "asset-bytes" {
		t.Fatalf("pulled asset content got %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, "assets", "manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}

	// 通道 A 生成：job 轮询到云端 SUCCEEDED。
	gen := callOK(t, srv, "arena.assets_generate", map[string]any{
		"project_root": root, "capability": "text_to_image",
		"input": map[string]any{"prompt": "a red cube"},
	})
	job := pollJob(t, srv, root, gen["job_id"].(string))
	if job["state"] != "succeeded" || job["cloud_task_id"] != "task1" {
		t.Fatalf("generate job unexpected: %v", job)
	}
}

// TestMCPAssetsModelTypes agents 查询模型类型只暴露类型标签，并把用户选定的 model_type 透传创建任务。
func TestMCPAssetsModelTypes(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "game")

	models := callOK(t, srv, "arena.assets_models", map[string]any{"capability": "image_to_model"})
	raw, err := json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Items []struct {
			ModelType string `json:"model_type"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Items) != 3 {
		t.Fatalf("items = %s, want 3 unique model types", raw)
	}
	if strings.Contains(string(raw), "hy-3d") || strings.Contains(string(raw), "tokenhub") {
		t.Fatalf("model list must not expose concrete model/provider names: %s", raw)
	}
	if parsed.Items[0].ModelType != "高模" || parsed.Items[1].ModelType != "高模极速版" || parsed.Items[2].ModelType != "低模" {
		t.Fatalf("model types = %s, want 高模/高模极速版/低模", raw)
	}

	gen := callOK(t, srv, "arena.assets_generate", map[string]any{
		"project_root": root, "capability": "image_to_model", "model_type": "高模极速版",
		"input": map[string]any{"image_asset_id": "a1"},
	})
	job := pollJob(t, srv, root, gen["job_id"].(string))
	if job["state"] != "succeeded" {
		t.Fatalf("generate job unexpected: %v", job)
	}
	if fc.lastTaskPayload["model_type"] != "高模极速版" {
		t.Fatalf("task payload = %v, want model_type 高模极速版", fc.lastTaskPayload)
	}
	if _, ok := fc.lastTaskPayload["provider"]; ok {
		t.Fatalf("task payload must not include provider: %v", fc.lastTaskPayload)
	}
}

// TestMCPBuildAndroid fake 工具链下 Android 全链路：check→导出→apksigner 指纹→receipt。
// 本机无真实 Godot/JDK/Android SDK 时本测试仍可证明装配与调用链契约；
// 真机工具链验收见阶段 1 文档回填的未达标项。
func newTestServerWithCloud(t *testing.T, root string) (*mcpserver.Server, *fakeCloud) {
	t.Helper()
	cloud, fc := newFakeCloud(t)
	server, err := mcpserver.NewServer(root)
	if err != nil {
		t.Fatal(err)
	}
	fakeClient := &client.Client{BaseURL: cloud.URL, APIKey: "ak_test", HTTP: &http.Client{}}
	server.Client = fakeClient
	server.Sync.Client = fakeClient
	server.AAR.Client = fakeClient
	t.Setenv("ARENA_GODOT_BIN", testfake.Godot(t))
	return server, fc
}

func TestMCPShareWebFlow(t *testing.T) {
	srv, fc := newTestServerWithCloud(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "game")
	callOK(t, srv, "arena.init", map[string]any{
		"project_root": root, "name": "测试游戏", "template": "益智消除类", "local_serial": true, "cloud_tunnel": false,
	})
	// 准备本地游戏主题图与 manifest，供 Agent 侧海报生成挑选并上传。
	sceneDir := filepath.Join(root, "assets", "scene")
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sceneDir, "scene.png"), testPosterBasePNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{"items": []any{map[string]any{
		"role": "scene", "path": "assets/scene/scene.png", "sha256": "x",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	out := callOK(t, srv, "arena.share_web", map[string]any{"project_root": root})
	if out["share_id"] != "share1" {
		t.Fatalf("unexpected share result: %v", out)
	}
	shareURL, _ := out["share_url"].(string)
	if !strings.Contains(shareURL, "play.local/shares/share1/") {
		t.Fatalf("unexpected share_url: %v", out)
	}
	if fc.uploadSHA == "" || fc.uploadSHA != fc.shareSHA {
		t.Fatalf("uploaded sha mismatch: upload=%q registered=%q", fc.uploadSHA, fc.shareSHA)
	}
	if fc.uploadSize == 0 {
		t.Fatal("empty upload received")
	}
	if out["zip_sha256"] != fc.shareSHA {
		t.Fatalf("result zip_sha256 mismatch: %v vs registered %q", out["zip_sha256"], fc.shareSHA)
	}
	if out["poster_asset_id"] != "poster-asset-1" || fc.boundPosterAsset != "poster-asset-1" {
		t.Fatalf("poster not generated/bound: out=%v bound=%q", out, fc.boundPosterAsset)
	}
	if out["poster_error"] != nil {
		t.Fatalf("unexpected poster_error: %v", out["poster_error"])
	}
	posterPath, _ := out["poster_path"].(string)
	if posterPath == "" {
		t.Fatalf("missing poster_path: %v", out)
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(posterPath)))
	if err != nil {
		t.Fatalf("local poster missing: %v", err)
	}
	posterImg, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode local poster: %v", err)
	}
	if posterImg.Bounds().Dx() != 1080 || posterImg.Bounds().Dy() != 1920 {
		t.Fatalf("poster size = %dx%d", posterImg.Bounds().Dx(), posterImg.Bounds().Dy())
	}
}

func TestMCPBuildAndroid(t *testing.T) {
	srv, root := setupProject(t)

	keystore := filepath.Join(root, "release.keystore")
	if err := os.WriteFile(keystore, []byte("fake-keystore"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARENA_KEYSTORE_PATH", keystore)
	t.Setenv("ARENA_KEYSTORE_ALIAS", "release")
	t.Setenv("ARENA_KEYSTORE_PASSWORD", "s3cret")
	t.Setenv("ARENA_APKSIGNER_BIN", testfake.Apksigner(t))

	started := callOK(t, srv, "arena.build", map[string]any{"project_root": root, "targets": []any{"android"}})
	job := pollJob(t, srv, root, started["job_id"].(string))
	if job["state"] != "succeeded" {
		t.Fatalf("android build job not succeeded: %v", job)
	}
	result, _ := job["result"].(map[string]any)
	artifacts, _ := result["artifacts"].([]any)
	if len(artifacts) != 1 {
		t.Fatalf("expected 1 artifact: %v", result)
	}
	artifact, _ := artifacts[0].(map[string]any)
	if artifact["target"] != "android" || artifact["cert_sha256"] != "AA:BB:CC:DD" {
		t.Fatalf("unexpected android artifact: %v", artifact)
	}
	receipt, _ := result["receipt"].(map[string]any)
	if h, _ := receipt["hardware_manifest_hash"].(string); h == "" {
		t.Fatalf("receipt hardware_manifest_hash empty: %v", receipt)
	}
	if _, err := os.Stat(filepath.Join(root, ".game-arena", "hardware.json")); err != nil {
		t.Fatalf("hardware.json not frozen: %v", err)
	}
	preset, _ := os.ReadFile(filepath.Join(root, "export_presets.cfg"))
	if !strings.Contains(string(preset), "__KEYSTORE_RELEASE__") || strings.Contains(string(preset), "s3cret") {
		t.Fatalf("preset not restored / password leaked:\n%s", preset)
	}
}

// TestPreviewHelperProcess 是 native preview 测试的替身子进程（仅当环境变量命中时驻留）。
func TestPreviewHelperProcess(t *testing.T) {
	if os.Getenv("ARENA_PREVIEW_HELPER") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func newPreviewServer(t *testing.T, root string) *mcpserver.Server {
	t.Helper()
	srv, err := mcpserver.NewServer(root)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return srv
}

// 缺本机产物时 native preview 应明确提示先构建本机目标，而不是引导去开编辑器。
func TestPreviewNativeMissingArtifact(t *testing.T) {
	root := t.TempDir()
	srv := newPreviewServer(t, root)
	_, err := srv.CallTool("arena.preview", map[string]any{"project_root": root})
	if err == nil || !strings.Contains(err.Error(), "本机目标") {
		t.Fatalf("expected missing-artifact hint, got %v", err)
	}
}

// native preview 应拉起已构建的本机可运行版本并可经 preview_stop 回收（darwin 产物为 zip 不直接拉起，单独处理）。
func TestPreviewNativeLaunchesHostBinary(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macos preview does not launch zip artifacts")
	}
	root := t.TempDir()
	target := localbuild.HostTarget()
	artifact := filepath.Join(root, ".game-arena", "build", target, localbuild.OutputName(target))
	if err := os.MkdirAll(filepath.Dir(artifact), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifact, []byte("fake-game"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newPreviewServer(t, root)
	srv.LaunchPreview = func(path string) (*exec.Cmd, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPreviewHelperProcess$")
		cmd.Env = append(os.Environ(), "ARENA_PREVIEW_HELPER=1")
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd, nil
	}
	out := callOK(t, srv, "arena.preview", map[string]any{"project_root": root})
	if out["target"] != target {
		t.Fatalf("preview target = %v, want %s", out["target"], target)
	}
	var pid int
	switch v := out["pid"].(type) {
	case int:
		pid = v
	case float64:
		pid = int(v)
	}
	if pid <= 0 {
		t.Fatalf("preview pid missing: %v", out)
	}
	stopped := callOK(t, srv, "arena.preview_stop", map[string]any{"session_id": out["session_id"]})
	if stopped["stopped"] != true {
		t.Fatalf("preview_stop = %v", stopped)
	}
}

// mode=web 保留浏览器托管路径：服务已有 Web 产物并可经 preview_stop 关闭。
func TestPreviewWebMode(t *testing.T) {
	root := t.TempDir()
	webDir := filepath.Join(root, ".game-arena", "build", "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("hello-web"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newPreviewServer(t, root)
	out := callOK(t, srv, "arena.preview", map[string]any{"project_root": root, "mode": "web"})
	url, _ := out["url"].(string)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("get preview: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "hello-web") {
		t.Fatalf("preview body = %q", body)
	}
	callOK(t, srv, "arena.preview_stop", map[string]any{"session_id": out["session_id"]})
}

func TestMCPInitOrientationHardParam(t *testing.T) {
	// 竖屏显式确认：落盘 720x1280/orientation=1。竖屏模板不传 orientation 时按模板推断并告警。
	srv := newTestServer(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "game")
	out := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root, "name": "竖屏游戏", "template": "益智消除类", "orientation": "竖屏",
		"local_serial": true, "cloud_tunnel": false,
	})
	if out["orientation"] != "portrait" {
		t.Fatalf("orientation got %v want portrait", out["orientation"])
	}
	project, _ := os.ReadFile(filepath.Join(root, "project.godot"))
	for _, want := range []string{"window/size/viewport_width=720", "window/handheld/orientation=1"} {
		if !strings.Contains(string(project), want) {
			t.Fatalf("portrait display missing %s:\n%s", want, project)
		}
	}
	// 未确认时回退横屏并告警，Agent 必须补确认（不静默当已确认）。
	root2 := filepath.Join(t.TempDir(), "game2")
	out2 := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root2, "name": "未确认游戏", "local_serial": false, "cloud_tunnel": false,
	})
	if out2["orientation"] != "landscape" {
		t.Fatalf("fallback orientation got %v want landscape", out2["orientation"])
	}
	foundConfirm := false
	switch warnings := out2["warnings"].(type) {
	case []string:
		for _, w := range warnings {
			if strings.Contains(w, "确认横竖屏") {
				foundConfirm = true
			}
		}
	case []any:
		for _, w := range warnings {
			if s, ok := w.(string); ok && strings.Contains(s, "确认横竖屏") {
				foundConfirm = true
			}
		}
	}
	if !foundConfirm {
		t.Fatalf("expected unconfirmed orientation warning, got %v", out2["warnings"])
	}
	// 非法方向直接拒绝。
	if _, err := srv.CallTool("arena.init", map[string]any{
		"project_root": filepath.Join(t.TempDir(), "bad"), "name": "坏方向", "orientation": "diagonal",
	}); err == nil || !strings.Contains(err.Error(), "屏幕方向只能填") {
		t.Fatalf("expected invalid orientation rejection, got %v", err)
	}
}

func TestMCPInitCloudTunnelIndependentFromSerial(t *testing.T) {
	// 本地串口与云端通信互不依赖：只开云不开串口也应正常生成、不被告警阻断。
	srv := newTestServer(t, filepath.Join(t.TempDir(), "server-root"))
	root := filepath.Join(t.TempDir(), "cloud-only")
	out := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root, "name": "仅云端", "orientation": "landscape",
		"local_serial": false, "cloud_tunnel": true,
	})
	for _, raw := range stringSliceOf(out["warnings"]) {
		if strings.Contains(raw, "local_serial") || strings.Contains(raw, "云隧道") {
			t.Fatalf("cloud_tunnel must be independent from local_serial, got warning: %v", out["warnings"])
		}
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "cloud_tunnel.gd")); err != nil {
		t.Fatalf("cloud_tunnel scaffold should be generated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "serial_bridge.gd")); !os.IsNotExist(err) {
		t.Fatalf("local_serial disabled must not generate serial_bridge.gd")
	}
}

func TestMCPInitTouchSerialHardParams(t *testing.T) {
	// 触屏设备禁止连续点击5次入口；B线直接拒绝并指引附录A；串口/触屏显式确认应落盘。
	srv := newTestServer(t, filepath.Join(t.TempDir(), "server-root"))
	// 触屏+5click 组合拒绝。
	if _, err := srv.CallTool("arena.init", map[string]any{
		"project_root": filepath.Join(t.TempDir(), "bad-touch"), "name": "触屏错配", "orientation": "landscape",
		"local_serial": false, "cloud_tunnel": false, "touchscreen": "touch", "backend_entry": "5click",
	}); err == nil || !strings.Contains(err.Error(), "不能用连续点击 5 次") {
		t.Fatalf("expected touch+5click rejection, got %v", err)
	}
	// B线拒绝。
	if _, err := srv.CallTool("arena.init", map[string]any{
		"project_root": filepath.Join(t.TempDir(), "bad-pure"), "name": "纯MCU", "product_type": "pure_mcu",
	}); err == nil || !strings.Contains(err.Error(), "纯 MCU") {
		t.Fatalf("expected pure_mcu rejection, got %v", err)
	}
	// 显式串口+触屏长按PIN 回显，并落盘 serial_config.json。
	root := filepath.Join(t.TempDir(), "game")
	out := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root, "name": "触屏串口", "orientation": "landscape",
		"local_serial": true, "cloud_tunnel": false,
		"serial_port": "ttyUSB0", "serial_baud_rate": 57600,
		"touchscreen": "touch", "backend_entry": "long_press_pin",
	})
	if out["touchscreen"] != "touch" || out["backend_entry"] != "long_press_pin" {
		t.Fatalf("touch/backend echo = %v/%v", out["touchscreen"], out["backend_entry"])
	}
	if out["serial_port"] != "ttyUSB0" || out["serial_baud_rate"] != float64(57600) && out["serial_baud_rate"] != 57600 {
		// JSON 数字经 structuredContent 可能是 float64 / int 两种回显，按数值比对。
		t.Fatalf("serial echo = %v/%v", out["serial_port"], out["serial_baud_rate"])
	}
	cfg, _ := os.ReadFile(filepath.Join(root, "scripts", "serial_config.json"))
	if !strings.Contains(string(cfg), "ttyUSB0") || !strings.Contains(string(cfg), "57600") {
		t.Fatalf("serial config not persisted: %s", string(cfg))
	}
	// 未确认时串口/触屏兜底并告警（不静默当已确认用）。
	root2 := filepath.Join(t.TempDir(), "game2")
	out2 := callOK(t, srv, "arena.init", map[string]any{
		"project_root": root2, "name": "未确认", "orientation": "landscape",
		"local_serial": true, "cloud_tunnel": false,
	})
	warns := strings.Join(stringSliceOf(out2["warnings"]), "\n")
	if !strings.Contains(warns, "串口端口") {
		t.Fatalf("expected serial unconfirmed warning, got %v", out2["warnings"])
	}
	if !strings.Contains(warns, "触屏") {
		t.Fatalf("expected touch unconfirmed warning, got %v", out2["warnings"])
	}
}

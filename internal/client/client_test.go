package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// 默认云端地址固定为平台域名；环境变量可覆盖（自托管/本地联调）。
func TestNewFromEnvDefaultGatewayURL(t *testing.T) {
	t.Setenv("ARENA_GATEWAY_URL", "")
	if got := NewFromEnv().BaseURL; got != DefaultGatewayURL {
		t.Fatalf("default gateway = %q, want %q", got, DefaultGatewayURL)
	}
	if DefaultGatewayURL != "https://gf.ccar.fun" {
		t.Fatalf("DefaultGatewayURL = %q, want https://gf.ccar.fun", DefaultGatewayURL)
	}
	t.Setenv("ARENA_GATEWAY_URL", "http://127.0.0.1:9100/")
	if got := NewFromEnv().BaseURL; got != "http://127.0.0.1:9100" {
		t.Fatalf("override gateway = %q", got)
	}
}

// 上传链路：建草稿 → 网关授权（prefix 为对象键目录）→ 直传 OSS → 确认生效。
func TestUploadAssetViaGatewayAuthorize(t *testing.T) {
	var gotKey, gotFile string
	oss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.FormValue("key")
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("oss form file: %v", err)
			return
		}
		defer file.Close()
		body, _ := io.ReadAll(file)
		gotFile = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer oss.Close()

	confirmed := false
	var gotPrefix string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/assets", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload["type"] != "image" || payload["file_name"] != "hero.png" {
			t.Errorf("draft payload = %v", payload)
		}
		_, _ = w.Write([]byte(`{"id":"a1","type":"image","name":"hero.png","status":"DRAFT","oss_key":"gamearena/deliver/d1/assets/a1.png"}`))
	})
	mux.HandleFunc("GET /api/uploads/authorize", func(w http.ResponseWriter, r *http.Request) {
		gotPrefix = r.URL.Query().Get("prefix")
		_, _ = w.Write([]byte(`{"accessid":"akid","host":"` + oss.URL + `","policy":"p","signature":"s"}`))
	})
	mux.HandleFunc("POST /api/assets/a1/confirm", func(w http.ResponseWriter, r *http.Request) {
		confirmed = true
		_, _ = w.Write([]byte(`{"id":"a1","type":"image","name":"hero.png","status":"ACTIVE","oss_key":"gamearena/deliver/d1/assets/a1.png","size":8}`))
	})
	gw := httptest.NewServer(mux)
	defer gw.Close()

	filePath := filepath.Join(t.TempDir(), "hero.png")
	if err := os.WriteFile(filePath, []byte("fake-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: gw.URL, APIKey: "ak_test", HTTP: gw.Client()}
	got, err := c.UploadAsset(context.Background(), filePath, "", "image", "image/png", map[string]any{"source": "test"})
	if err != nil {
		t.Fatalf("upload asset: %v", err)
	}
	if got.ID != "a1" || got.Status != "ACTIVE" {
		t.Fatalf("confirmed asset = %+v", got)
	}
	if gotPrefix != "gamearena/deliver/d1/assets" {
		t.Fatalf("authorize prefix = %q", gotPrefix)
	}
	if gotKey != "gamearena/deliver/d1/assets/a1.png" || gotFile != "fake-png" {
		t.Fatalf("oss upload key=%q file=%q", gotKey, gotFile)
	}
	if !confirmed {
		t.Fatal("confirm not called")
	}
}

// 401 必须给出可操作的申请指引（指到平台 API Key 页面），而不是只回 unauthorized。
func TestStatusErrorUnauthorizedHint(t *testing.T) {
	err := statusError(401, []byte(`{"error":{"code":"unauthorized","message":"unauthorized"}}`))
	if err.Code != apierr.CodeUnauthorized {
		t.Fatalf("code = %q", err.Code)
	}
	hint, _ := err.Details["hint"].(string)
	if !strings.Contains(hint, "https://gf.ccar.fun") || !strings.Contains(hint, "ARENA_API_KEY") {
		t.Fatalf("hint missing apply guidance: %q", hint)
	}
}

// 硬件项目登记与模型分享的请求体字段必须与 game-service 契约一致。
func TestCreateHardwareProjectAndShareKindPayloads(t *testing.T) {
	var projectPayload map[string]any
	var sharePayload map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/game/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&projectPayload)
		_, _ = w.Write([]byte(`{"id":"p9"}`))
	})
	mux.HandleFunc("POST /api/game/projects/p9/shares", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sharePayload)
		_, _ = w.Write([]byte(`{"share_id":"s1","state":"PENDING","upload_url":"http://upload","upload_expires_at":"2030-01-01T00:00:00Z","expires_at":"2030-01-08T00:00:00Z"}`))
	})
	gw := httptest.NewServer(mux)
	defer gw.Close()
	c := &Client{BaseURL: gw.URL, APIKey: "ak_test", HTTP: gw.Client()}

	projectID, err := c.CreateHardwareProject(context.Background(), "街机机台")
	if err != nil || projectID != "p9" {
		t.Fatalf("CreateHardwareProject = %q err=%v", projectID, err)
	}
	if projectPayload["project_type"] != "hardware" || projectPayload["name"] != "街机机台" {
		t.Fatalf("hardware project payload = %v", projectPayload)
	}

	created, err := c.CreateShareKind(context.Background(), "p9", 2, "model", strings.Repeat("a", 64), 12345)
	if err != nil || created.ShareID != "s1" {
		t.Fatalf("CreateShareKind = %+v err=%v", created, err)
	}
	if sharePayload["kind"] != "model" || sharePayload["spec_version"] != float64(2) || sharePayload["zip_size"] != float64(12345) {
		t.Fatalf("model share payload = %v", sharePayload)
	}

	sharePayload = nil
	if _, err := c.CreateShare(context.Background(), "p9", 2, strings.Repeat("a", 64), 12345); err != nil {
		t.Fatalf("CreateShare: %v", err)
	}
	if sharePayload["kind"] != "game_web" {
		t.Fatalf("default share kind payload = %v", sharePayload)
	}
}

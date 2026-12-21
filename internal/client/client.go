// Package client 是 arena-toolkit 的云端 HTTP 客户端：经网关以 API Key 调用
// game-service / asset-service。短调用默认 30 秒上下文；下载等长调用不设总超时
// （由调用方 ctx 控制），避免大文件在慢速链路上被总超时掐断（schema v1 §1）。
package client

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// Client 云端 API 客户端。
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// DefaultGatewayURL 开源包固定接入的官方云端地址；ARENA_GATEWAY_URL 可覆盖（自托管/本地联调）。
const DefaultGatewayURL = "https://gf.ccar.fun"

// NewFromEnv 从环境变量构造：ARENA_GATEWAY_URL（缺省 DefaultGatewayURL）、
// ARENA_API_KEY（ak_ 前缀明文，缺失时云端调用返回 unauthorized）。
func NewFromEnv() *Client {
	base := strings.TrimSpace(os.Getenv("ARENA_GATEWAY_URL"))
	if base == "" {
		base = DefaultGatewayURL
	}
	return &Client{
		BaseURL: strings.TrimRight(base, "/"),
		APIKey:  strings.TrimSpace(os.Getenv("ARENA_API_KEY")),
		HTTP:    &http.Client{},
	}
}

func (c *Client) shortCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 30*time.Second)
}

// ProjectRef 项目登记引用。
type ProjectRef struct {
	ID string `json:"id"`
}

// SpecView GET spec 返回体（game-service ProjectSpec 的线格式子集）。
type SpecView struct {
	ID       string `json:"id"`
	Version  int    `json:"version"`
	SpecJSON string `json:"spec_json"`
}

// AARIndexEntry AAR 索引条目（已验证矩阵行）。
type AARIndexEntry struct {
	GodotVersion string `json:"godot_version"`
	AARVersion   string `json:"aar_version"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size"`
	DownloadURL  string `json:"download_url"`
}

// CreateProject 在云端登记新项目，返回 project_id。
func (c *Client) CreateProject(ctx context.Context, name, godotVersion string) (string, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var project ProjectRef
	if err := c.doJSON(ctx, http.MethodPost, "/api/game/projects", map[string]any{
		"name": name, "godot_version": godotVersion, "project_type": "game",
	}, &project); err != nil {
		return "", err
	}
	return project.ID, nil
}

// CreateHardwareProject 在云端登记硬件设计项目（分支 hardware），返回 project_id。
func (c *Client) CreateHardwareProject(ctx context.Context, name string) (string, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var project ProjectRef
	if err := c.doJSON(ctx, http.MethodPost, "/api/game/projects", map[string]any{
		"name": name, "project_type": "hardware",
	}, &project); err != nil {
		return "", err
	}
	return project.ID, nil
}

// GetRules 拉取规则束原始 JSON（缓存策略在 assetsync 层）。
func (c *Client) GetRules(ctx context.Context) (json.RawMessage, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, "/api/game/toolkit/rules", nil, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// GetSpec 读取项目最新已确认规格书。
func (c *Client) GetSpec(ctx context.Context, projectID string) (SpecView, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var spec SpecView
	if err := c.doJSON(ctx, http.MethodGet, "/api/game/projects/"+projectID+"/spec", nil, &spec); err != nil {
		return SpecView{}, err
	}
	return spec, nil
}

// SpecSync 同步本地规格文件；冲突时 apierr 的 Details 含 current_version/current_hash。
func (c *Client) SpecSync(ctx context.Context, projectID string, baseVersion int, baseHash string, spec any) (version int, hash string, err error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out struct {
		SpecVersion int    `json:"spec_version"`
		Hash        string `json:"hash"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/game/projects/"+projectID+"/spec-sync", map[string]any{
		"base_version": baseVersion, "base_hash": baseHash, "spec": spec,
	}, &out); err != nil {
		return 0, "", err
	}
	return out.SpecVersion, out.Hash, nil
}

// ListResources 读取最新已确认规格版本的资源表，返回条目原始 JSON 与版本号。
func (c *Client) ListResources(ctx context.Context, projectID string) (items json.RawMessage, specVersion int, err error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out struct {
		Items       json.RawMessage `json:"items"`
		SpecVersion int             `json:"spec_version"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/game/projects/"+projectID+"/resources", nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Items, out.SpecVersion, nil
}

// ResourcesSync 同步本地资源文件（按 role upsert，哈希乐观并发）。
func (c *Client) ResourcesSync(ctx context.Context, projectID string, specVersion int, baseHash string, items any) (hash string, updated json.RawMessage, err error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out struct {
		Hash  string          `json:"hash"`
		Items json.RawMessage `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/game/projects/"+projectID+"/resources/sync", map[string]any{
		"spec_version": specVersion, "base_hash": baseHash, "items": items,
	}, &out); err != nil {
		return "", nil, err
	}
	return out.Hash, out.Items, nil
}

// ListAAR 查询 AAR 已验证矩阵索引（godotVersion 非空时精确过滤）。
func (c *Client) ListAAR(ctx context.Context, godotVersion string) ([]AARIndexEntry, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	path := "/api/game/toolkit/aar"
	if godotVersion != "" {
		path += "?godot=" + godotVersion
	}
	var out struct {
		Entries []AARIndexEntry `json:"entries"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// AssetDownloadURL 向 asset-service 索取资产签名下载 URL（15 分钟口径）。
func (c *Client) AssetDownloadURL(ctx context.Context, assetID string) (string, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out struct {
		URL string `json:"url"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/assets/"+assetID+"/download", nil, &out); err != nil {
		return "", err
	}
	return out.URL, nil
}

// DownloadBytes 下载 URL 内容（相对路径按 BaseURL 解析；不设总超时，由 ctx 控制）。
func (c *Client) DownloadBytes(ctx context.Context, rawURL string) ([]byte, error) {
	target := rawURL
	if strings.HasPrefix(target, "/") {
		target = c.BaseURL + target
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeInvalidArgument, "invalid download url")
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, "download failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, "read download failed")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode, data)
	}
	return data, nil
}

// CreateAssetTask 提交云生成任务（通道 A），返回云端 task id。
// 每次提交生成独立幂等键（服务端必填）：同一工具调用内的云端重试靠它命中同一任务。
func (c *Client) CreateAssetTask(ctx context.Context, payload any) (string, error) {
	return c.CreateAssetTaskWithKey(ctx, payload, newIdempotencyKey())
}

// CreateAssetTaskWithKey 以指定幂等键提交云生成任务：同键重复提交返回同一任务，不会重复计费。
func (c *Client) CreateAssetTaskWithKey(ctx context.Context, payload any, idempotencyKey string) (string, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out map[string]any
	headers := map[string]string{"Idempotency-Key": idempotencyKey}
	if err := c.doJSONHeaders(ctx, http.MethodPost, "/api/tasks", payload, headers, &out); err != nil {
		return "", err
	}
	for _, key := range []string{"id", "task_id"} {
		if v, ok := out[key].(string); ok && v != "" {
			return v, nil
		}
	}
	return "", apierr.New(apierr.CodeUpstreamFailure, "create asset task returned no task id")
}

// AssetTaskOutput 云生成任务输出资产引用。
type AssetTaskOutput struct {
	AssetID   string `json:"asset_id"`
	Role      string `json:"role"`
	SortOrder int    `json:"sort_order"`
}

// AssetModelOption 某能力下启用的生成模型选项；ModelType 为平台模型类型标签（如高模/低模）。
type AssetModelOption struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	ModelType string `json:"model_type,omitempty"`
}

// ListAssetModels 查询某能力下全部启用的模型选项。
func (c *Client) ListAssetModels(ctx context.Context, capability string) ([]AssetModelOption, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	path := "/api/tasks/models?capability=" + url.QueryEscape(capability)
	var out struct {
		Items []AssetModelOption `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AssetTaskState 云生成任务状态视图（含输出资产引用与失败原因）。
type AssetTaskState struct {
	Status       string            `json:"status"`
	Progress     int               `json:"progress"`
	Outputs      []AssetTaskOutput `json:"outputs"`
	ErrorCode    string            `json:"error_code,omitempty"`
	ErrorMessage string            `json:"error_message,omitempty"`
}

// GetAssetTask 查询云生成任务状态。
func (c *Client) GetAssetTask(ctx context.Context, taskID string) (AssetTaskState, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var state AssetTaskState
	if err := c.doJSON(ctx, http.MethodGet, "/api/tasks/"+taskID, nil, &state); err != nil {
		return AssetTaskState{}, err
	}
	return state, nil
}

// PostBuildReceipt 回传构建凭证。端点未落地（404）时返回 uploaded=false 且不报错，
// 本地 receipt 文件仍是权威记录，待服务端登记端点合入后自动开始上传。
func (c *Client) PostBuildReceipt(ctx context.Context, receipt any) (receiptID string, uploaded bool, err error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out struct {
		ReceiptID string `json:"receipt_id"`
	}
	status, body, doErr := c.doRaw(ctx, http.MethodPost, "/api/game/toolkit/build-receipts", receipt)
	if status == http.StatusNotFound {
		return "", false, nil
	}
	if doErr != nil {
		return "", false, doErr
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return "", false, statusError(status, body)
	}
	_ = json.Unmarshal(body, &out)
	return out.ReceiptID, true, nil
}

// ShareCreated 分享登记响应（直传授权）。
type ShareCreated struct {
	ShareID         string    `json:"share_id"`
	State           string    `json:"state"`
	UploadURL       string    `json:"upload_url"`
	UploadExpiresAt time.Time `json:"upload_expires_at"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// CreateShare 登记游戏 Web 分享并取直传授权；缺省 kind=game_web。
func (c *Client) CreateShare(ctx context.Context, projectID string, specVersion int, zipSHA256 string, zipSize int64) (ShareCreated, error) {
	return c.CreateShareKind(ctx, projectID, specVersion, "game_web", zipSHA256, zipSize)
}

// CreateShareKind 登记指定类型的分享（game_web / model）并取直传授权。
func (c *Client) CreateShareKind(ctx context.Context, projectID string, specVersion int, kind, zipSHA256 string, zipSize int64) (ShareCreated, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out ShareCreated
	err := c.doJSON(ctx, http.MethodPost, "/api/game/projects/"+projectID+"/shares", map[string]any{
		"spec_version": specVersion,
		"kind":         kind,
		"zip_sha256":   zipSHA256,
		"zip_size":     zipSize,
	}, &out)
	if err != nil {
		return ShareCreated{}, err
	}
	return out, nil
}

// ConfirmShare 直传完成后确认生效，返参为分享视图（ACTIVE 时含播放 URL）。
func (c *Client) ConfirmShare(ctx context.Context, projectID, shareID string) (map[string]any, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/game/projects/"+projectID+"/shares/"+shareID+"/confirm", map[string]any{}, &out)
	return out, err
}

// BindSharePoster 把 Agent 生成并上传 OSS 的推广海报资产绑定到分享记录。
func (c *Client) BindSharePoster(ctx context.Context, projectID, shareID, assetID string) (map[string]any, error) {
	ctx, cancel := c.shortCtx(ctx)
	defer cancel()
	var out map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/game/projects/"+projectID+"/shares/"+shareID+"/poster",
		map[string]any{"asset_id": assetID}, &out)
	return out, err
}

// UploadBytes 以预签名 URL 直传本地 zip 文件（不经网关、不带 API Key）。
// 不设总超时（由调用方 ctx 控制），与下载同口径。
func (c *Client) UploadBytes(ctx context.Context, rawURL, filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "open share package failed")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "stat share package failed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, rawURL, f)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeInvalidArgument, "build upload request failed")
	}
	req.ContentLength = info.Size()
	req.Header.Set("Content-Type", "application/zip")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUpstreamFailure, fmt.Sprintf("share upload failed: %v", err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError(resp.StatusCode, data)
	}
	return nil
}

// UploadedAsset 资产建草稿/确认返回的视图子集。
type UploadedAsset struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	OSSKey   string `json:"oss_key"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
}

// uploadPolicy 网关上传授权接口返回的 OSS 直传凭据（img2 签发，字段顺序与 OSS PostObject 约定一致）。
type uploadPolicy struct {
	AccessID  string `json:"accessid"`
	Host      string `json:"host"`
	Policy    string `json:"policy"`
	Signature string `json:"signature"`
	Dir       string `json:"dir"`
}

// UploadAsset 上传本地文件成为正式资产：建草稿 → 经网关上传授权接口取凭据（API Key
// 会话由网关转 crawler 版授权）→ 本机直传 OSS（字节不经网关）→ 确认生效（服务端再做
// 大小/MIME/内容校验）。返回确认后的资产视图，asset_id 供后处理任务引用。
func (c *Client) UploadAsset(ctx context.Context, filePath, name, assetType, mimeType string, metadata map[string]any) (UploadedAsset, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return UploadedAsset{}, apierr.Wrap(err, apierr.CodeUnavailable, "stat upload file failed")
	}
	if info.IsDir() || info.Size() <= 0 {
		return UploadedAsset{}, apierr.Invalid("素材文件为空或不是文件")
	}
	if mimeType == "" {
		mimeType = mime.TypeByExtension(strings.ToLower(filepath.Ext(filePath)))
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	fileName := filepath.Base(filePath)
	if name == "" {
		name = fileName
	}
	var draft UploadedAsset
	payload := map[string]any{
		"type": assetType, "name": name, "file_name": fileName,
		"mime_type": mimeType, "metadata": metadata,
	}
	headers := map[string]string{"Idempotency-Key": newIdempotencyKey()}
	if err := c.doJSONHeaders(ctx, http.MethodPost, "/api/assets", payload, headers, &draft); err != nil {
		return UploadedAsset{}, err
	}
	if draft.ID == "" || draft.OSSKey == "" {
		return UploadedAsset{}, apierr.New(apierr.CodeUpstreamFailure, "create asset draft returned no oss_key")
	}
	prefix := path.Dir(draft.OSSKey)
	if prefix == "." || prefix == "/" || strings.Contains(prefix, "..") {
		return UploadedAsset{}, apierr.New(apierr.CodeUpstreamFailure, "invalid oss_key from server")
	}
	var policy uploadPolicy
	if err := c.doJSON(ctx, http.MethodGet, "/api/uploads/authorize?prefix="+url.QueryEscape(prefix), nil, &policy); err != nil {
		return UploadedAsset{}, err
	}
	if policy.Host == "" || policy.AccessID == "" || policy.Policy == "" || policy.Signature == "" {
		return UploadedAsset{}, apierr.New(apierr.CodeUpstreamFailure, "incomplete upload policy")
	}
	if err := c.postObject(ctx, policy, draft.OSSKey, filePath, mimeType); err != nil {
		return UploadedAsset{}, err
	}
	var confirmed UploadedAsset
	if err := c.doJSON(ctx, http.MethodPost, "/api/assets/"+draft.ID+"/confirm", nil, &confirmed); err != nil {
		return UploadedAsset{}, err
	}
	return confirmed, nil
}

// postObject 以 OSS PostObject 约定直传单个文件（字段顺序固定、file 最后），流式不整块读内存。
func (c *Client) postObject(ctx context.Context, policy uploadPolicy, key, filePath, contentType string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "open upload file failed")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "stat upload file failed")
	}
	boundary := "----gamearena" + newIdempotencyKey()
	fields := [][2]string{
		{"key", key},
		{"OSSAccessKeyId", policy.AccessID},
		{"policy", policy.Policy},
		{"signature", policy.Signature},
		{"success_action_status", "200"},
	}
	var preamble bytes.Buffer
	for _, field := range fields {
		fmt.Fprintf(&preamble, "--%s\r\nContent-Disposition: form-data; name=%q\r\n\r\n%s\r\n", boundary, field[0], field[1])
	}
	fmt.Fprintf(&preamble, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=%q\r\nContent-Type: %s\r\n\r\n",
		boundary, path.Base(key), contentType)
	epilogue := []byte("\r\n--" + boundary + "--\r\n")
	total := int64(preamble.Len()) + info.Size() + int64(len(epilogue))
	body := io.MultiReader(bytes.NewReader(preamble.Bytes()), io.LimitReader(f, info.Size()), bytes.NewReader(epilogue))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, policy.Host, body)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeInvalidArgument, "build upload request failed")
	}
	req.ContentLength = total
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Content-Length", strconv.FormatInt(total, 10))
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUpstreamFailure, fmt.Sprintf("direct upload failed: %v", err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return statusError(resp.StatusCode, data)
	}
	return nil
}

// newIdempotencyKey 生成一次性幂等键（随机熵失败时回退时间戳）。
func newIdempotencyKey() string {
	buf := make([]byte, 16)
	if _, err := cryptorand.Read(buf); err != nil {
		return fmt.Sprintf("arena-%d", time.Now().UnixNano())
	}
	return "arena-" + hex.EncodeToString(buf)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	return c.doJSONHeaders(ctx, method, path, body, nil, out)
}

func (c *Client) doJSONHeaders(ctx context.Context, method, path string, body any, headers map[string]string, out any) error {
	status, data, err := c.doRawHeaders(ctx, method, path, body, headers)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return statusError(status, data)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return apierr.Wrap(err, apierr.CodeUpstreamFailure, "decode cloud response failed")
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, method, path string, body any) (int, []byte, error) {
	return c.doRawHeaders(ctx, method, path, body, nil)
}

func (c *Client) doRawHeaders(ctx context.Context, method, path string, body any, headers map[string]string) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, apierr.Wrap(err, apierr.CodeInvalidArgument, "encode request failed")
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return 0, nil, apierr.Wrap(err, apierr.CodeInvalidArgument, "build cloud request failed")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, fmt.Sprintf("cloud request failed: %v", err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp.StatusCode, nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, "read cloud response failed")
	}
	return resp.StatusCode, data, nil
}

// statusError 把 HTTP 状态映射为 schema v1 错误码，并透传冲突详情字段。
func statusError(status int, body []byte) *apierr.Error {
	code := codeForStatus(status)
	message := http.StatusText(status)
	details := map[string]any{"status": status}
	if code == apierr.CodeUnauthorized {
		details["hint"] = "未配置或无效的 API Key：请到 https://gf.ccar.fun 登录后在「API Key」页面申请 Key 并设置环境变量 ARENA_API_KEY（已配置时请确认未过期/未吊销）"
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		CurrentVersion *int   `json:"current_version"`
		CurrentHash    string `json:"current_hash"`
		Hash           string `json:"hash"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil {
		if envelope.Error.Message != "" {
			message = envelope.Error.Message
		}
		if envelope.CurrentVersion != nil {
			details["current_version"] = *envelope.CurrentVersion
		}
		if envelope.CurrentHash != "" {
			details["current_hash"] = envelope.CurrentHash
		}
		if envelope.Hash != "" {
			details["hash"] = envelope.Hash
		}
	}
	return &apierr.Error{Code: code, Message: message, Details: details}
}

func codeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return apierr.CodeInvalidArgument
	case http.StatusUnauthorized:
		return apierr.CodeUnauthorized
	case http.StatusForbidden:
		return apierr.CodeForbidden
	case http.StatusNotFound:
		return apierr.CodeNotFound
	case http.StatusConflict:
		return apierr.CodeConflict
	case http.StatusTooManyRequests:
		return apierr.CodeQuotaExceeded
	case http.StatusBadGateway:
		return apierr.CodeUpstreamFailure
	case http.StatusServiceUnavailable:
		return apierr.CodeUnavailable
	default:
		return apierr.CodeUpstreamFailure
	}
}

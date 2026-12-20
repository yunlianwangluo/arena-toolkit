// Package assetsync 实现本地文件与云端登记副本的同步（schema v1 §2.3–§2.6）：
// spec/resources 以本地文件为工作副本、云端为登记副本，哈希乐观并发；
// 素材 pull 写 assets/manifest.json，通道 B 素材 push 只登记元数据+哈希、本体留本地。
package assetsync

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/client"
)

// RulesCacheTTL 规则束本地缓存有效期（schema v1 §1）。
const RulesCacheTTL = 24 * time.Hour

// SyncState 同步状态（.game-arena/sync-state.json）。
type SyncState struct {
	ProjectID     string    `json:"project_id"`
	SpecVersion   int       `json:"spec_version"`
	SpecHash      string    `json:"spec_hash"`
	ResourcesHash string    `json:"resources_hash"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// SpecEnvelope .game-arena/spec.json 文件形态。
type SpecEnvelope struct {
	SpecVersion int            `json:"spec_version"`
	Hash        string         `json:"hash"`
	Spec        map[string]any `json:"spec"`
}

// ResourcesEnvelope .game-arena/resources.json 文件形态。
type ResourcesEnvelope struct {
	SpecVersion int              `json:"spec_version"`
	Hash        string           `json:"hash"`
	Items       []map[string]any `json:"items"`
}

// Service 同步服务。
type Service struct {
	Client *client.Client
	Root   string
	Now    func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) arenaDir() string { return filepath.Join(s.Root, ".game-arena") }

// LoadState 读取同步状态；无文件时返回空状态。
func (s *Service) LoadState() (SyncState, error) {
	data, err := os.ReadFile(filepath.Join(s.arenaDir(), "sync-state.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return SyncState{}, nil
		}
		return SyncState{}, apierr.Wrap(err, apierr.CodeUnavailable, "read sync state failed")
	}
	var state SyncState
	if err := json.Unmarshal(data, &state); err != nil {
		return SyncState{}, apierr.Wrap(err, apierr.CodeUnavailable, "sync state corrupted")
	}
	return state, nil
}

func (s *Service) saveState(state SyncState) error {
	state.UpdatedAt = s.now()
	return writeJSONFile(filepath.Join(s.arenaDir(), "sync-state.json"), state)
}

// LoadSpec 读取本地规格信封。
func (s *Service) LoadSpec() (SpecEnvelope, error) {
	data, err := os.ReadFile(filepath.Join(s.arenaDir(), "spec.json"))
	if err != nil {
		return SpecEnvelope{}, apierr.NotFound("本地 spec.json 不存在，先 arena init 或 spec pull")
	}
	var env SpecEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return SpecEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "spec.json 损坏")
	}
	if env.Spec == nil {
		env.Spec = map[string]any{}
	}
	return env, nil
}

func (s *Service) saveSpec(env SpecEnvelope) error {
	hash, err := canonical.HashValue(canonical.StripDeployHardware(env.Spec))
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "hash spec failed")
	}
	env.Hash = hash
	if err := writeJSONFile(filepath.Join(s.arenaDir(), "spec.json"), env); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write spec.json failed")
	}
	return nil
}

// LoadResources 读取本地资源信封。
func (s *Service) LoadResources() (ResourcesEnvelope, error) {
	data, err := os.ReadFile(filepath.Join(s.arenaDir(), "resources.json"))
	if err != nil {
		return ResourcesEnvelope{}, apierr.NotFound("本地 resources.json 不存在，先 derive 或 resources pull")
	}
	var env ResourcesEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ResourcesEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "resources.json 损坏")
	}
	if env.Items == nil {
		env.Items = []map[string]any{}
	}
	return env, nil
}

func (s *Service) saveResources(env ResourcesEnvelope) error {
	hash, err := resourcesHash(env.Items)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "hash resources failed")
	}
	env.Hash = hash
	if err := writeJSONFile(filepath.Join(s.arenaDir(), "resources.json"), env); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write resources.json failed")
	}
	return nil
}

func resourcesHash(items []map[string]any) (string, error) {
	if len(items) == 0 {
		return canonical.HashJSON([]byte("[]"))
	}
	return canonical.HashValue(items)
}

// PullSpec 拉取云端已确认规格并落盘。
func (s *Service) PullSpec(ctx context.Context, projectID string) (SpecEnvelope, error) {
	view, err := s.Client.GetSpec(ctx, projectID)
	if err != nil {
		return SpecEnvelope{}, err
	}
	spec := map[string]any{}
	if strings.TrimSpace(view.SpecJSON) != "" {
		if err := json.Unmarshal([]byte(view.SpecJSON), &spec); err != nil {
			return SpecEnvelope{}, apierr.Wrap(err, apierr.CodeUpstreamFailure, "cloud spec corrupted")
		}
	}
	env := SpecEnvelope{SpecVersion: view.Version, Spec: spec}
	if err := s.saveSpec(env); err != nil {
		return SpecEnvelope{}, err
	}
	state, err := s.LoadState()
	if err != nil {
		return SpecEnvelope{}, err
	}
	state.ProjectID = projectID
	state.SpecVersion = view.Version
	state.SpecHash = env.Hash
	if err := s.saveState(state); err != nil {
		return SpecEnvelope{}, err
	}
	env.Hash = state.SpecHash
	return env, nil
}

// PushSpec 推送本地规格（base 取同步状态，冲突透传云端版本/哈希）。
func (s *Service) PushSpec(ctx context.Context, projectID string) (SpecEnvelope, error) {
	env, err := s.LoadSpec()
	if err != nil {
		return SpecEnvelope{}, err
	}
	state, err := s.LoadState()
	if err != nil {
		return SpecEnvelope{}, err
	}
	version, hash, err := s.Client.SpecSync(ctx, projectID, state.SpecVersion, state.SpecHash, env.Spec)
	if err != nil {
		return SpecEnvelope{}, err
	}
	env.SpecVersion = version
	env.Hash = hash
	if err := writeJSONFile(filepath.Join(s.arenaDir(), "spec.json"), env); err != nil {
		return SpecEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "write spec.json failed")
	}
	state.ProjectID = projectID
	state.SpecVersion = version
	state.SpecHash = hash
	if err := s.saveState(state); err != nil {
		return SpecEnvelope{}, err
	}
	return env, nil
}

// PullResources 拉取云端资源表并落盘。
func (s *Service) PullResources(ctx context.Context, projectID string) (ResourcesEnvelope, error) {
	raw, specVersion, err := s.Client.ListResources(ctx, projectID)
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	items, err := decodeItems(raw)
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	env := ResourcesEnvelope{SpecVersion: specVersion, Items: items}
	if err := s.saveResources(env); err != nil {
		return ResourcesEnvelope{}, err
	}
	state, err := s.LoadState()
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	state.ProjectID = projectID
	state.SpecVersion = specVersion
	state.ResourcesHash = env.Hash
	if err := s.saveState(state); err != nil {
		return ResourcesEnvelope{}, err
	}
	return env, nil
}

// DeriveResources 按已确认规格与规则束在本地派生资源基线并落盘（重复调用幂等）。
// 服务端派生随托管链下线：模板必备角色由规则束同源导出，本地按同一规则束建基线；
// 自定义模板没有确定性基线，须由本地 Agent 编辑 resources.json 后再 push。
// 基线不含服务端提示词参数（params_json）：生成参数由云生成通道在任务内组装。
func (s *Service) DeriveResources(ctx context.Context, projectID string) (ResourcesEnvelope, error) {
	specEnv, err := s.LoadSpec()
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	templateName, _ := specEnv.Spec["template"].(string)
	if strings.TrimSpace(templateName) == "" {
		return ResourcesEnvelope{}, apierr.Invalid("spec.json 缺少 template，先 arena spec_get 拉取规格")
	}
	state, err := s.LoadState()
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	specVersion := state.SpecVersion
	if specVersion == 0 {
		specVersion = specEnv.SpecVersion
	}
	// 同版本已有本地基线时直接返回，保证重复调用幂等。
	if existing, err := s.LoadResources(); err == nil && len(existing.Items) > 0 && existing.SpecVersion == specVersion {
		return existing, nil
	}
	rules, err := s.Rules(ctx, false)
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	type resourceRole struct {
		Role       string `json:"role"`
		Category   string `json:"category"`
		AssetType  string `json:"asset_type"`
		Capability string `json:"capability"`
		Hint       string `json:"hint"`
		Manual     bool   `json:"manual"`
	}
	var bundle struct {
		Templates []struct {
			Name      string         `json:"name"`
			Custom    bool           `json:"custom"`
			Resources []resourceRole `json:"resources"`
		} `json:"templates"`
	}
	if err := json.Unmarshal(rules.Bundle, &bundle); err != nil {
		return ResourcesEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "rules bundle corrupted")
	}
	var roles []resourceRole
	found := false
	for _, tmpl := range bundle.Templates {
		if tmpl.Name != templateName {
			continue
		}
		found = true
		if tmpl.Custom {
			return ResourcesEnvelope{}, apierr.Invalid("自定义模板没有确定性基线，请由本地 Agent 编辑 resources.json 后 arena.resources_push 同步")
		}
		roles = tmpl.Resources
		break
	}
	if !found {
		return ResourcesEnvelope{}, apierr.Invalid("模板不在规则束内: " + templateName)
	}
	items := make([]map[string]any, 0, len(roles))
	for i, role := range roles {
		items = append(items, map[string]any{
			"role":        role.Role,
			"name":        role.Role,
			"description": role.Hint,
			"category":    role.Category,
			"asset_type":  role.AssetType,
			"capability":  role.Capability,
			"manual":      role.Manual,
			"status":      "PENDING",
			"order":       i,
		})
	}
	env := ResourcesEnvelope{SpecVersion: specVersion, Items: items}
	hash, err := resourcesHash(items)
	if err != nil {
		return ResourcesEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "hash resources failed")
	}
	env.Hash = hash
	if err := s.saveResources(env); err != nil {
		return ResourcesEnvelope{}, err
	}
	state.ProjectID = projectID
	if state.SpecVersion == 0 {
		state.SpecVersion = specVersion
	}
	state.ResourcesHash = hash
	if err := s.saveState(state); err != nil {
		return ResourcesEnvelope{}, err
	}
	return env, nil
}

// PushResources 推送本地资源文件（按 role upsert 在服务端完成）。
func (s *Service) PushResources(ctx context.Context, projectID string) (ResourcesEnvelope, error) {
	env, err := s.LoadResources()
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	state, err := s.LoadState()
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	hash, updatedRaw, err := s.Client.ResourcesSync(ctx, projectID, env.SpecVersion, state.ResourcesHash, env.Items)
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	items, err := decodeItems(updatedRaw)
	if err != nil {
		return ResourcesEnvelope{}, err
	}
	env.Items = items
	env.Hash = hash
	if err := writeJSONFile(filepath.Join(s.arenaDir(), "resources.json"), env); err != nil {
		return ResourcesEnvelope{}, apierr.Wrap(err, apierr.CodeUnavailable, "write resources.json failed")
	}
	state.ProjectID = projectID
	if state.SpecVersion == 0 {
		state.SpecVersion = env.SpecVersion
	}
	state.ResourcesHash = hash
	if err := s.saveState(state); err != nil {
		return ResourcesEnvelope{}, err
	}
	return env, nil
}

// ManifestItem assets/manifest.json 单条。
type ManifestItem struct {
	Role           string `json:"role"`
	Path           string `json:"path"`
	SHA256         string `json:"sha256"`
	AssetID        string `json:"asset_id,omitempty"`
	AssetVersionID string `json:"asset_version_id,omitempty"`
}

// LoadManifest 读取工程 assets/manifest.json 条目；文件缺失或损坏时返回空列表。
func (s *Service) LoadManifest() []ManifestItem {
	return loadManifest(s.Root)
}

// validRole 校验素材 role 命名：只允许字母、数字、下划线、连字符。
// role 会拼进本地文件路径，含分隔符或 .. 的取值必须在下载前拒绝（防路径穿越逃逸出工程）。
func validRole(role string) bool {
	if role == "" || role == "." || role == ".." {
		return false
	}
	for _, c := range role {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// safeAssetPath 把请求的文件名解析为 assets/ 内的绝对路径；越界（绝对路径、.. 段、反斜杠）一律拒绝。
func safeAssetPath(root, filename string) (string, error) {
	if strings.TrimSpace(filename) == "" || strings.Contains(filename, "\\") {
		return "", apierr.Invalid(fmt.Sprintf("素材文件名不合法: %q", filename))
	}
	for _, seg := range strings.Split(filename, "/") {
		if seg == ".." {
			return "", apierr.Invalid(fmt.Sprintf("素材文件名不合法: %q", filename))
		}
	}
	clean := strings.TrimPrefix(path.Clean("/"+filename), "/")
	if clean == "" || clean == "." {
		return "", apierr.Invalid(fmt.Sprintf("素材文件名不合法: %q", filename))
	}
	assetsDir := filepath.Join(root, "assets")
	full := filepath.Join(assetsDir, filepath.FromSlash(clean))
	rel, err := filepath.Rel(assetsDir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", apierr.Invalid(fmt.Sprintf("素材文件名不合法: %q", filename))
	}
	return full, nil
}

// PullAssets 拉取已确认云端素材进 assets/<role>/ 并刷新 manifest。
func (s *Service) PullAssets(ctx context.Context, projectID string) ([]ManifestItem, error) {
	env, err := s.LoadResources()
	if err != nil {
		// 无本地资源表则先拉云端。
		env, err = s.PullResources(ctx, projectID)
		if err != nil {
			return nil, err
		}
	}
	manifest := loadManifest(s.Root)
	byRole := map[string]ManifestItem{}
	for _, item := range manifest {
		byRole[item.Role] = item
	}
	for _, item := range env.Items {
		status, _ := item["status"].(string)
		assetID, _ := item["asset_id"].(string)
		if status != "CONFIRMED" || assetID == "" {
			continue
		}
		role, _ := item["role"].(string)
		if !validRole(role) {
			return nil, apierr.Invalid(fmt.Sprintf("资源 role 不合法，拒绝写出工程目录: %q", role))
		}
		url, err := s.Client.AssetDownloadURL(ctx, assetID)
		if err != nil {
			return nil, err
		}
		data, err := s.Client.DownloadBytes(ctx, url)
		if err != nil {
			return nil, err
		}
		filename := role + extForItem(item)
		// 按 role 分子目录落盘，避免素材堆在 assets/ 根下（AGENTS.md §2）。
		rel := "assets/" + role + "/" + filename
		full := filepath.Join(s.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, apierr.Wrap(err, apierr.CodeUnavailable, "create assets dir failed")
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write asset file failed")
		}
		versionID, _ := item["asset_version_id"].(string)
		byRole[role] = ManifestItem{
			Role: role, Path: rel, SHA256: canonical.HashFileBytes(data),
			AssetID: assetID, AssetVersionID: versionID,
		}
	}
	out := make([]ManifestItem, 0, len(byRole))
	for _, item := range byRole {
		out = append(out, item)
	}
	sortManifest(out)
	if err := writeJSONFile(filepath.Join(s.Root, "assets", "manifest.json"), map[string]any{"items": out}); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write manifest failed")
	}
	return out, nil
}

// PushItem 通道 B 单条登记入参（本体文件位于 assets/<Filename>）。
type PushItem struct {
	Role         string `json:"role"`
	Filename     string `json:"filename"`
	SourceURL    string `json:"source_url,omitempty"`
	License      string `json:"license,omitempty"`
	DownloadedAt string `json:"downloaded_at,omitempty"`
	DurationMS   int    `json:"duration_ms,omitempty"`
}

// PushAssets 登记通道 B 本地素材：校验文件存在→算哈希→合并进资源表（CONFIRMED）→同步上云。
func (s *Service) PushAssets(ctx context.Context, projectID string, pushes []PushItem) (ResourcesEnvelope, error) {
	env, err := s.LoadResources()
	if err != nil {
		env, err = s.PullResources(ctx, projectID)
		if err != nil {
			return ResourcesEnvelope{}, err
		}
	}
	byRole := map[string]map[string]any{}
	for i := range env.Items {
		if role, _ := env.Items[i]["role"].(string); role != "" {
			byRole[role] = env.Items[i]
		}
	}
	for _, push := range pushes {
		full, err := safeAssetPath(s.Root, push.Filename)
		if err != nil {
			return ResourcesEnvelope{}, err
		}
		hash, err := canonical.HashFile(full)
		if err != nil {
			return ResourcesEnvelope{}, apierr.Invalid(fmt.Sprintf("本地素材不存在: assets/%s", push.Filename))
		}
		params := map[string]any{"local_sha256": hash}
		if push.SourceURL != "" {
			params["source_url"] = push.SourceURL
		}
		if push.License != "" {
			params["license"] = push.License
		}
		if push.DownloadedAt != "" {
			params["downloaded_at"] = push.DownloadedAt
		}
		if push.DurationMS > 0 {
			params["duration_ms"] = push.DurationMS
		}
		paramsJSON, _ := json.Marshal(params)
		if existing, ok := byRole[push.Role]; ok {
			merged := parseParamsJSON(stringValue(existing["params_json"]))
			for k, v := range params {
				merged[k] = v
			}
			mergedJSON, _ := json.Marshal(merged)
			existing["params_json"] = string(mergedJSON)
			existing["status"] = "CONFIRMED"
			continue
		}
		category, assetType := inferCategory(push.Filename)
		item := map[string]any{
			"role": push.Role, "name": push.Filename, "description": "",
			"category": category, "asset_type": assetType, "capability": "",
			"manual": true, "params_json": string(paramsJSON), "status": "CONFIRMED",
			"order": len(env.Items),
		}
		env.Items = append(env.Items, item)
		byRole[push.Role] = item
	}
	if err := s.saveResources(env); err != nil {
		return ResourcesEnvelope{}, err
	}
	return s.PushResources(ctx, projectID)
}

// UploadAsset 把本地素材文件字节上传到后台成为正式资产（与 PushAssets 只登记元数据互补），
// 返回的 asset_id 供 image_to_image/animation_to_sprite/image_cutout 等后处理任务引用。
// relPath 必须是工程 assets/ 下的相对路径。
func (s *Service) UploadAsset(ctx context.Context, relPath, name, assetType string) (client.UploadedAsset, error) {
	full, err := safeAssetPath(s.Root, relPath)
	if err != nil {
		return client.UploadedAsset{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return client.UploadedAsset{}, apierr.Invalid(fmt.Sprintf("本地素材不存在: assets/%s", relPath))
	}
	if info.IsDir() || info.Size() <= 0 {
		return client.UploadedAsset{}, apierr.Invalid(fmt.Sprintf("素材文件为空或不是文件: assets/%s", relPath))
	}
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(full)))
	if assetType == "" {
		switch {
		case strings.HasPrefix(mimeType, "image/"):
			assetType = "image"
		case strings.HasPrefix(mimeType, "video/"):
			assetType = "video"
		case strings.HasPrefix(mimeType, "audio/"):
			assetType = "audio"
		default:
			return client.UploadedAsset{}, apierr.Invalid("无法推断资产类型（仅支持按扩展名推断 image/video/audio），请显式传 type")
		}
	}
	hash, err := canonical.HashFile(full)
	if err != nil {
		return client.UploadedAsset{}, apierr.Wrap(err, apierr.CodeUnavailable, "hash local asset failed")
	}
	metadata := map[string]any{"source": "arena-toolkit assets_upload", "local_sha256": hash}
	return s.Client.UploadAsset(ctx, full, name, assetType, mimeType, metadata)
}

// RulesResult 规则束拉取结果（缓存命中信息）。
type RulesResult struct {
	Bundle    json.RawMessage `json:"-"`
	Stale     bool            `json:"stale"`
	FetchedAt time.Time       `json:"fetched_at"`
}

// Rules 拉取规则束并管理 24 小时本地缓存；云端不可达时用过期缓存并标记 stale。
func (s *Service) Rules(ctx context.Context, refresh bool) (RulesResult, error) {
	cachePath := filepath.Join(s.arenaDir(), "rules.json")
	cached, cachedAt, cacheErr := readRulesCache(cachePath)
	if !refresh && cacheErr == nil && s.now().Sub(cachedAt) < RulesCacheTTL {
		return RulesResult{Bundle: cached, FetchedAt: cachedAt}, nil
	}
	raw, err := s.Client.GetRules(ctx)
	if err != nil {
		if cacheErr == nil {
			return RulesResult{Bundle: cached, FetchedAt: cachedAt, Stale: true}, nil
		}
		return RulesResult{}, err
	}
	now := s.now()
	if writeErr := writeJSONFile(cachePath, map[string]any{
		"fetched_at": now.Unix(),
		"bundle":     raw,
	}); writeErr != nil {
		return RulesResult{}, apierr.Wrap(writeErr, apierr.CodeUnavailable, "write rules cache failed")
	}
	return RulesResult{Bundle: raw, FetchedAt: now}, nil
}

func readRulesCache(path string) (json.RawMessage, time.Time, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	var envelope struct {
		FetchedAt int64           `json:"fetched_at"`
		Bundle    json.RawMessage `json:"bundle"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, time.Time{}, err
	}
	if len(envelope.Bundle) == 0 {
		return nil, time.Time{}, fmt.Errorf("empty rules cache")
	}
	return envelope.Bundle, time.Unix(envelope.FetchedAt, 0), nil
}

func loadManifest(root string) []ManifestItem {
	data, err := os.ReadFile(filepath.Join(root, "assets", "manifest.json"))
	if err != nil {
		return nil
	}
	var manifest struct {
		Items []ManifestItem `json:"items"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return nil
	}
	return manifest.Items
}

func sortManifest(items []ManifestItem) {
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].Role < items[i].Role {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
}

func decodeItems(raw json.RawMessage) ([]map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []map[string]any{}, nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, "decode resource items failed")
	}
	if items == nil {
		items = []map[string]any{}
	}
	return items, nil
}

func extForItem(item map[string]any) string {
	assetType, _ := item["asset_type"].(string)
	switch assetType {
	case "image", "sprite_sheet":
		return ".png"
	case "audio":
		return ".mp3"
	case "video", "animation_2d":
		return ".mp4"
	case "model_3d":
		return ".glb"
	case "data", "sprite_manifest":
		return ".json"
	case "document":
		return ".md"
	default:
		return ".bin"
	}
}

func inferCategory(filename string) (category, assetType string) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".mp3", ".wav", ".ogg":
		return "audio", "audio"
	case ".json":
		return "data", "data"
	case ".mp4", ".webm", ".mov":
		return "art", "video"
	case ".png", ".jpg", ".jpeg", ".webp":
		return "art", "image"
	default:
		return "art", "image"
	}
}

func parseParamsJSON(raw string) map[string]any {
	params := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return params
	}
	_ = json.Unmarshal([]byte(raw), &params)
	return params
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func writeJSONFile(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

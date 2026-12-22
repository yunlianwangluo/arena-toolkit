package mcpserver

import (
	"context"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/poster"
)

// posterPollTimeout 海报底图生成轮询总预算；超时不阻断分享，只返回警告由用户重试。
const posterPollTimeout = 5 * time.Minute

// sharePosterResult Agent 侧生成并上传的推广海报结果。
type sharePosterResult struct {
	AssetID   string
	LocalPath string
}

// generateSharePoster 通过主题图生成推广底图，合成二维码与街机工坊信息后保存到 OSS。
// 游戏 Web 与 3D 模型分享共用该流程；图片生成使用当前 API Key 所属账号的积分
// （任务幂等键绑定 share_id，一次分享只计费一次）。
func (s *Server) generateSharePoster(ctx context.Context, root, projectID, shareID, shareURL string) (sharePosterResult, error) {
	syncSvc := s.syncFor(root)
	specEnv, err := syncSvc.LoadSpec()
	if err != nil {
		// 本地规格缺失只影响提示词上下文，不阻断分享海报生成，显式记录原因便于排查。
		fmt.Fprintf(os.Stderr, "share poster: load local spec failed (project_id=%s): %v\n", projectID, err)
	}
	resEnv, resErr := syncSvc.LoadResources()
	if resErr != nil {
		fmt.Fprintf(os.Stderr, "share poster: load local resources failed (project_id=%s): %v\n", projectID, resErr)
	}
	candidates := s.themeCandidates(root, syncSvc, resEnv)
	theme, ok := poster.SelectTheme(candidates)
	if !ok {
		return sharePosterResult{}, apierr.Unavailable("未找到可用的主题图（先在 assets/ 或 .game-arena/hardware/ 准备场景/效果图等图片素材）")
	}
	themeAssetID, err := s.resolveThemeAssetID(ctx, projectID, theme)
	if err != nil {
		return sharePosterResult{}, err
	}
	// 平台图生图带参考图只支持 1:1/3:4/4:3，底图用 768:1024 竖版 3:4，合成时居中裁成 9:16 竖屏海报。
	prompt := poster.BuildPosterPrompt(specEnv.Spec, theme)
	payload := map[string]any{
		"capability": "image_to_image",
		"input": map[string]any{
			"content_image_asset_id": themeAssetID,
			"prompt":                 prompt,
			"resolution":             "768:1024",
		},
	}
	taskID, err := s.Client.CreateAssetTaskWithKey(ctx, payload, "arena-share-poster-"+shareID)
	if err != nil {
		return sharePosterResult{}, err
	}
	generatedAssetID, err := s.waitPosterTask(ctx, taskID)
	if err != nil {
		return sharePosterResult{}, err
	}
	url, err := s.Client.AssetDownloadURL(ctx, generatedAssetID)
	if err != nil {
		return sharePosterResult{}, err
	}
	baseImage, err := s.Client.DownloadBytes(ctx, url)
	if err != nil {
		return sharePosterResult{}, err
	}
	logoBytes, logoErr := s.resolveShareLogo(ctx, candidates)
	if logoErr != nil {
		// Logo 缺失/不可用只降级为无 Logo 海报，不阻断分享与二维码；显式记录原因便于排查。
		fmt.Fprintf(os.Stderr, "share poster: load game logo failed (share_id=%s): %v\n", shareID, logoErr)
		logoBytes = nil
	}
	posterBytes, err := poster.Compose(poster.Options{
		BaseImage: baseImage,
		LogoImage: logoBytes,
		ShareURL:  shareURL,
		Host:      gatewayHost(s.Client.BaseURL),
	})
	if err != nil {
		return sharePosterResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "合成推广海报失败")
	}
	relPath := filepath.ToSlash(filepath.Join(".game-arena", "share", "posters", shareID+".png"))
	localPath := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return sharePosterResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "保存推广海报失败")
	}
	if err := os.WriteFile(localPath, posterBytes, 0o644); err != nil {
		return sharePosterResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "保存推广海报失败")
	}
	uploaded, err := s.Client.UploadAsset(ctx, localPath, "推广海报-"+shareID, "image", "image/png", map[string]any{
		"source":     "arena-toolkit share poster",
		"project_id": projectID,
		"share_id":   shareID,
	})
	if err != nil {
		return sharePosterResult{}, err
	}
	if uploaded.ID == "" || uploaded.Status != "ACTIVE" {
		return sharePosterResult{}, apierr.New(apierr.CodeUpstreamFailure, "推广海报上传未生效: "+uploaded.Status)
	}
	if _, err := s.Client.BindSharePoster(ctx, projectID, shareID, uploaded.ID); err != nil {
		return sharePosterResult{}, err
	}
	return sharePosterResult{AssetID: uploaded.ID, LocalPath: relPath}, nil
}

// attachSharePoster 为已生效分享生成并绑定推广海报，把结果字段写入工具输出。
// 海报失败不阻断分享链接返回，显式带出 poster_error 并记录失败日志。
func (s *Server) attachSharePoster(ctx context.Context, root, projectID, shareID, toolName, shareURL string, out map[string]any) {
	shareURL = strings.TrimSpace(shareURL)
	if shareURL == "" {
		out["poster_error"] = "确认分享未返回 share_url，跳过推广海报生成"
		return
	}
	posterRes, posterErr := s.generateSharePoster(ctx, root, projectID, shareID, shareURL)
	if posterErr != nil {
		fmt.Fprintf(os.Stderr, "%s poster skipped (share_id=%s): %v\n", toolName, shareID, posterErr)
		out["poster_error"] = errPosterWarning(posterErr)
		return
	}
	out["poster_asset_id"] = posterRes.AssetID
	out["poster_path"] = posterRes.LocalPath
}

// resolveShareLogo 找到游戏 Logo 素材并读取字节用于海报顶部叠加；未配置 Logo 时返回空（不阻断海报）。
func (s *Server) resolveShareLogo(ctx context.Context, candidates []poster.ThemeCandidate) ([]byte, error) {
	var logo poster.ThemeCandidate
	found := false
	for _, c := range candidates {
		role := strings.ToLower(strings.TrimSpace(c.Role))
		if role != "game_logo" && role != "logo" {
			continue
		}
		if !found || (logo.LocalPath == "" && c.LocalPath != "") {
			logo = c
			found = true
		}
	}
	if !found {
		return nil, nil
	}
	if logo.LocalPath != "" {
		data, err := os.ReadFile(logo.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("read game logo %s: %w", logo.LocalPath, err)
		}
		return data, nil
	}
	if logo.AssetID == "" {
		return nil, nil
	}
	url, err := s.Client.AssetDownloadURL(ctx, logo.AssetID)
	if err != nil {
		return nil, err
	}
	return s.Client.DownloadBytes(ctx, url)
}

// resolveThemeAssetID 优先从本地主题图重新上传获取新 asset_id，本地缺失时退回云端 asset_id。
func (s *Server) resolveThemeAssetID(ctx context.Context, projectID string, theme poster.ThemeCandidate) (string, error) {
	if theme.LocalPath != "" {
		uploaded, err := s.Client.UploadAsset(ctx, theme.LocalPath, theme.Name, "image", mime.TypeByExtension(strings.ToLower(filepath.Ext(theme.LocalPath))), map[string]any{
			"source":     "arena-toolkit share poster theme",
			"project_id": projectID,
			"role":       theme.Role,
		})
		if err != nil {
			if theme.AssetID != "" {
				return theme.AssetID, nil
			}
			return "", err
		}
		if uploaded.ID != "" && uploaded.Status == "ACTIVE" {
			return uploaded.ID, nil
		}
		if theme.AssetID != "" {
			return theme.AssetID, nil
		}
		return "", apierr.Unavailable("游戏主题图上传未生效: " + uploaded.Status)
	}
	if theme.AssetID != "" {
		return theme.AssetID, nil
	}
	return "", apierr.Unavailable("游戏主题图缺少本地文件与云端资产引用")
}

// waitPosterTask 轮询云端生成任务直至成功并返回结果资产 id。
func (s *Server) waitPosterTask(ctx context.Context, taskID string) (string, error) {
	deadlineCtx, cancel := context.WithTimeout(ctx, posterPollTimeout)
	defer cancel()
	interval := 2 * time.Second
	for {
		state, err := s.Client.GetAssetTask(deadlineCtx, taskID)
		if err != nil {
			return "", err
		}
		switch state.Status {
		case "SUCCEEDED", "ARCHIVED":
			for _, output := range state.Outputs {
				if output.Role == "result" && output.AssetID != "" {
					return output.AssetID, nil
				}
			}
			return "", apierr.New(apierr.CodeUpstreamFailure, "推广海报生成任务没有结果资产")
		case "FAILED", "CANCELLED":
			message := firstNonEmpty(state.ErrorMessage, state.ErrorCode, state.Status)
			return "", apierr.New(apierr.CodeUpstreamFailure, "推广海报生成失败: "+message)
		}
		select {
		case <-deadlineCtx.Done():
			return "", apierr.Timeout("推广海报生成超时").WithDetails(map[string]any{"cloud_task_id": taskID})
		case <-time.After(interval):
		}
		if interval < 5*time.Second {
			interval += time.Second
		}
	}
}

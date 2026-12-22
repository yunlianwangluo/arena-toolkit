package mcpserver

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/modelviewer"
)

const maxModelShareBytes = 90 << 20

// toolShareModel 把本地 GLB 与离线 WebGL 查看页打成 zip，复用游戏分享的登记/直传/确认链路，
// 分享类型标记为 model；返回的 share_url 打开即为浏览器内可旋转缩放的模型查看页。
func (s *Server) toolShareModel(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	modelArg := strings.TrimSpace(argString(args, "model_path"))
	if modelArg == "" {
		return nil, apierr.Invalid("model_path 不能为空（本地 .glb 文件路径）")
	}
	modelPath := modelArg
	if !filepath.IsAbs(modelPath) {
		modelPath = filepath.Join(root, filepath.FromSlash(modelArg))
	}
	if !strings.EqualFold(filepath.Ext(modelPath), ".glb") {
		return nil, apierr.Invalid("share_model 当前仅支持 .glb 模型文件")
	}
	info, err := os.Stat(modelPath)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return nil, apierr.Invalid("模型文件不存在或为空: " + modelPath)
	}
	if info.Size() > maxModelShareBytes {
		return nil, apierr.Invalid("模型文件超过分享大小限制（90MiB）")
	}
	if err := validateGLBHeader(modelPath); err != nil {
		return nil, err
	}
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	if projectID == "" {
		return nil, apierr.Unavailable("云端项目未登记（project_id 为空），无法分享模型：先联网执行 arena.hardware_init 或 spec 同步")
	}
	state, err := s.syncFor(root).LoadState()
	if err != nil {
		return nil, err
	}
	specVersion := argInt(args, "spec_version", state.SpecVersion)
	title := strings.TrimSpace(argString(args, "title"))
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	}

	pkgDir, err := os.MkdirTemp("", "arena-model-share-*")
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "create model share dir failed")
	}
	defer os.RemoveAll(pkgDir)
	if err := os.WriteFile(filepath.Join(pkgDir, "index.html"), modelviewer.HTML(title), 0o644); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write viewer html failed")
	}
	if err := copyFile(modelPath, filepath.Join(pkgDir, "model.glb")); err != nil {
		return nil, err
	}
	zipPath, sha, size, err := zipDirToFile(pkgDir)
	if err != nil {
		return nil, err
	}
	defer os.Remove(zipPath)

	ctx := context.Background()
	created, err := s.Client.CreateShareKind(ctx, projectID, specVersion, "model", sha, size)
	if err != nil {
		return nil, err
	}
	if err := s.Client.UploadBytes(ctx, created.UploadURL, zipPath); err != nil {
		return nil, err
	}
	view, err := s.Client.ConfirmShare(ctx, projectID, created.ShareID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"share_id":   created.ShareID,
		"share_url":  view["share_url"],
		"expires_at": view["expires_at"],
		"kind":       "model",
		"title":      title,
		"model_path": filepath.ToSlash(modelPath),
		"zip_sha256": sha,
		"zip_size":   size,
	}
	// 与 arena.share_web 同一套海报流程：Agent 侧用机台参考效果图生成推广海报并绑定分享，
	// 失败不阻断查看链接返回，显式带出 poster_error。
	shareURL, _ := view["share_url"].(string)
	s.attachSharePoster(ctx, root, projectID, created.ShareID, "arena.share_model", shareURL, out)
	return out, nil
}

func validateGLBHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "open model file failed")
	}
	defer f.Close()
	var header [12]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return apierr.Invalid("模型文件不是有效的 GLB（文件过短）")
	}
	if binary.LittleEndian.Uint32(header[0:4]) != 0x46546C67 {
		return apierr.Invalid("模型文件不是有效的 GLB（缺少 glTF 文件头）")
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "open model file failed")
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "create model copy failed")
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return apierr.Wrap(err, apierr.CodeUnavailable, "copy model failed")
	}
	if err := out.Close(); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "close model copy failed")
	}
	return nil
}

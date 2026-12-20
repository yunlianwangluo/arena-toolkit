package mcpserver

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
	"github.com/gamearena/arena-toolkit/internal/localbuild"
	"github.com/gamearena/arena-toolkit/internal/scaffold"
)

// toolShareWeb 本地构建 web→打包 zip→云端登记取直传授权→预签名直传→确认生效。
// 与 schema v1 §2.11 一致；web 每次重新构建保证产物新鲜，打包临时文件用后删除。
func (s *Server) toolShareWeb(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	syncSvc := s.syncFor(root)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	if projectID == "" {
		return nil, apierr.Unavailable("云端项目未登记（project_id 为空），无法分享：先联网执行 arena init 或 spec 同步")
	}
	state, err := syncSvc.LoadState()
	if err != nil {
		return nil, err
	}
	specVersion := argInt(args, "spec_version", state.SpecVersion)

	ctx := context.Background()
	bin := godotenv.Discover().Path
	exporter := &localbuild.Exporter{GodotBin: bin}
	webDir := filepath.Join(root, ".game-arena", "build", "web")
	if _, err := exporter.Export(ctx, root, "web", webDir); err != nil {
		return nil, err
	}
	zipPath, sha, size, err := zipDirToFile(webDir)
	if err != nil {
		return nil, err
	}
	defer os.Remove(zipPath)

	created, err := s.Client.CreateShare(ctx, projectID, specVersion, sha, size)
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
		"zip_sha256": sha,
		"zip_size":   size,
	}
	// 海报在 Agent 侧用游戏主题图生成（消耗账号积分一次），合成二维码与街机工坊信息后
	// 上传 OSS 并绑定到分享记录；失败不阻断试玩链接返回，但显式带出 poster_error。
	shareURL, ok := view["share_url"].(string)
	if !ok || shareURL == "" {
		out["poster_error"] = "确认分享未返回 share_url，跳过推广海报生成"
		return out, nil
	}
	posterRes, posterErr := s.generateSharePoster(ctx, root, projectID, created.ShareID, shareURL)
	if posterErr != nil {
		fmt.Fprintf(os.Stderr, "arena.share_web poster skipped (share_id=%s): %v\n", created.ShareID, posterErr)
		out["poster_error"] = errPosterWarning(posterErr)
		return out, nil
	}
	out["poster_asset_id"] = posterRes.AssetID
	out["poster_path"] = posterRes.LocalPath
	return out, nil
}

// zipDirToFile 把目录确定性打包为临时 zip 文件（条目序即 WalkDir 词序），
// 返回路径、整包 SHA256 与字节数。
func zipDirToFile(dir string) (string, string, int64, error) {
	f, err := os.CreateTemp("", "arena-share-*.zip")
	if err != nil {
		return "", "", 0, apierr.Wrap(err, apierr.CodeUnavailable, "create share package temp file failed")
	}
	path := f.Name()
	fail := func(err error) (string, string, int64, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", "", 0, err
	}
	h := sha256.New()
	zw := zip.NewWriter(io.MultiWriter(f, h))
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, src)
		closeErr := src.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if walkErr != nil {
		return fail(apierr.Wrap(walkErr, apierr.CodeUnavailable, "zip share package failed"))
	}
	if err := zw.Close(); err != nil {
		return fail(apierr.Wrap(err, apierr.CodeUnavailable, "finalize share package failed"))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", "", 0, apierr.Wrap(err, apierr.CodeUnavailable, "close share package failed")
	}
	info, err := os.Stat(path)
	if err != nil {
		_ = os.Remove(path)
		return "", "", 0, apierr.Wrap(err, apierr.CodeUnavailable, "stat share package failed")
	}
	return path, hex.EncodeToString(h.Sum(nil)), info.Size(), nil
}

// toolUpdate 按 platform-manifest.json 受管清单刷新平台文件（arena update）。
func (s *Server) toolUpdate(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	res, err := scaffold.Update(root)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"updated":   res.Updated,
		"unchanged": res.Unchanged,
		"conflicts": res.Conflicts,
		"missing":   res.Missing,
	}, nil
}

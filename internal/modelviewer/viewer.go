// Package modelviewer 生成随模型分享包一起托管的离线 WebGL 查看页。
// 查看页不依赖外部 CDN：分享宿主启用了 COEP/COOP，外链脚本会被浏览器拦截。
package modelviewer

import (
	_ "embed"
	"html"
	"strings"
)

//go:embed viewer.html
var viewerHTML string

// HTML 返回带标题的独立模型查看页；模型文件名固定为同目录 model.glb。
func HTML(title string) []byte {
	if strings.TrimSpace(title) == "" {
		title = "3D 模型预览"
	}
	out := strings.ReplaceAll(viewerHTML, "__TITLE__", html.EscapeString(title))
	return []byte(out)
}

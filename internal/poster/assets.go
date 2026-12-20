package poster

import _ "embed"

// 平台品牌素材由脚本预渲染为透明底 PNG，避免 Agent 侧依赖本机中文字体。

//go:embed assets/brand_icon.png
var brandIconPNG []byte

//go:embed assets/brand_name.png
var brandNamePNG []byte

//go:embed assets/brand_en.png
var brandEnPNG []byte

//go:embed assets/brand_tagline.png
var brandTaglinePNG []byte

//go:embed assets/scan_play.png
var scanPlayPNG []byte

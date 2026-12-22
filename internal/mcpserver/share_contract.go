package mcpserver

// 分享海报跨模块契约，与共享模块 game_arena/shareprotocol/poster.go 保持一致：
// 任务幂等键前缀用于 asset-service 吊销分享时定位海报生成任务，
// metadata.source 标记用于识别随分享上传的主题图与成品海报，避免误删资源库原有素材。
const (
	sharePosterTaskKeyPrefix = "arena-share-poster-"
	sharePosterThemeSource   = "arena-toolkit share poster theme"
	sharePosterUploadSource  = "arena-toolkit share poster"
)

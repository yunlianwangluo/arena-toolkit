// Package orientation 是屏幕方向（横屏/竖屏）硬参数的唯一落脚点。
// 规格书 presentation.orientation、arena.init 入参、project.godot [display] 与
// arena.check 一致性校验共用同一归一化与视口口径，避免各处各写一套方向判断。
package orientation

import (
	"fmt"
	"strings"
)

// 规范方向值（与规格书槽位约束一致的小写枚举）。
const (
	Landscape = "landscape"
	Portrait  = "portrait"
)

// 默认视口：街机两类屏共用同一分辨率，故意只差方向，不引入机型私有尺寸。
const (
	LandscapeWidth  = 1280
	LandscapeHeight = 720
	PortraitWidth   = 720
	PortraitHeight  = 1280
)

// Godot window/handheld/orientation 的整数枚举（DisplayServer.ScreenOrientation）。
const (
	HandheldLandscape = 0
	HandheldPortrait  = 1
)

// Normalize 把规格书/入参的方向写法归一为 landscape/portrait。
// 空串返回 "" 表示未填写；非法返回错误，调用方按 invalid_argument 处理。
func Normalize(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", nil
	}
	switch strings.ToLower(t) {
	case Landscape, "横屏":
		return Landscape, nil
	case Portrait, "竖屏":
		return Portrait, nil
	default:
		return "", fmt.Errorf("屏幕方向只能填横屏（landscape）或竖屏（portrait），收到：%q", raw)
	}
}

// Viewport 返回方向对应的视口宽高与 Android 方向锁整数。
// 空值按横屏兜底（与 Godot 默认一致），调用方应在缺省时已给用户确认提示。
func Viewport(normalized string) (width, height, handheld int) {
	if normalized == Portrait {
		return PortraitWidth, PortraitHeight, HandheldPortrait
	}
	return LandscapeWidth, LandscapeHeight, HandheldLandscape
}

// FromTemplate 按模板名推断方向（模板名本身带方向时可默认，仍需用户点确认）。
// 含“横/竖屏”这种双向模板不推断，返回 "" 要求显式确认；注意“横/竖屏”中“横屏”不连续，须按“横”“竖”单字判断。
func FromTemplate(templateName string) string {
	hasLandscape := strings.Contains(templateName, "横")
	hasPortrait := strings.Contains(templateName, "竖")
	if hasPortrait && !hasLandscape {
		return Portrait
	}
	if hasLandscape && !hasPortrait {
		return Landscape
	}
	return ""
}

// ParseSpecOrientation 从规格 map 取方向并归一（平铺键优先，兼容嵌套写法）。
// 缺失返回 ""，与规格书可选字段一样的跳过语义。
func ParseSpecOrientation(spec map[string]any) (string, error) {
	if raw, ok := spec["presentation.orientation"]; ok {
		if s, ok := raw.(string); ok {
			return Normalize(s)
		}
		if raw != nil {
			return Normalize(fmt.Sprint(raw))
		}
	}
	if pres, ok := spec["presentation"].(map[string]any); ok {
		if raw, ok := pres["orientation"]; ok {
			if s, ok := raw.(string); ok {
				return Normalize(s)
			}
		}
	}
	if raw, ok := spec["orientation"]; ok {
		if s, ok := raw.(string); ok {
			return Normalize(s)
		}
	}
	return "", nil
}

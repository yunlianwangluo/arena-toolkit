// Package touchscreen 是触屏与后台入口硬参数的唯一落脚点。
// arena.init 入参、规格书 hardware.touchscreen/hardware.backend_entry、
// scaffold 校验共用同一归一化，避免各处各写一套触屏判断。
package touchscreen

import (
	"fmt"
	"strings"
)

// 产品线（§0.5 分流：Godot 线 vs 纯 MCU 复用 PCB 线）。
const (
	ProductAndroidMCU = "android_mcu"
	ProductPureMCU    = "pure_mcu"
)

// 触屏规范值（规格书 hardware.touchscreen）。
const (
	Touch    = "touch"
	NonTouch = "non_touch"
)

// 后台入口规范值（规格书 hardware.backend_entry）。
const (
	Backend5Click        = "5click"
	BackendLongPressPIN  = "long_press_pin"
	BackendPhysicalCombo = "physical_combo"
	BackendMCUButton     = "mcu_button"
	BackendMenuCombo     = "menu_combo"
)

// NormalizeTouch 把入参/规格的触屏写法归一为 touch/non_touch。
// 空串返回 "" 表示未填写；非法返回错误，调用方按 invalid_argument 处理。
func NormalizeTouch(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", nil
	}
	switch strings.ToLower(t) {
	case Touch, "touchscreen", "触屏", "触摸屏", "yes", "true", "1":
		return Touch, nil
	case NonTouch, "non-touch", "nontouch", "非触屏", "非触摸屏", "no", "false", "0":
		return NonTouch, nil
	default:
		return "", fmt.Errorf("是否触屏只能填触屏（touch）或非触屏（non_touch），收到：%q", raw)
	}
}

// NormalizeBackendEntry 把后台入口写法归一为规范枚举；空串返回 "" 表示未填写。
func NormalizeBackendEntry(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", nil
	}
	switch t {
	case Backend5Click, "连续点击5次", "连续点击 5 次":
		return Backend5Click, nil
	case BackendLongPressPIN, "隐藏区长按", "长按PIN", "长按+PIN":
		return BackendLongPressPIN, nil
	case BackendPhysicalCombo, "物理键组合", "物理组合键":
		return BackendPhysicalCombo, nil
	case BackendMCUButton, "MCU后台按钮", "mcu后台按钮", "专用后台按钮":
		return BackendMCUButton, nil
	case BackendMenuCombo, "菜单键连击", "菜单连击":
		return BackendMenuCombo, nil
	default:
		return "", fmt.Errorf("后台入口只能填 5click / long_press_pin / physical_combo / mcu_button / menu_combo 之一，收到：%q", raw)
	}
}

// NormalizeProductType 把产品线写法归一；空串返回 "" 由调用方按默认线兜底。
func NormalizeProductType(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", nil
	}
	switch strings.ToLower(t) {
	case ProductAndroidMCU, "a", "android+mcu", "android", "安卓+单片机":
		return ProductAndroidMCU, nil
	case ProductPureMCU, "b", "pure-mcu", "纯mcu", "纯单片机":
		return ProductPureMCU, nil
	default:
		return "", fmt.Errorf("产品线只能填 android_mcu（A线）或 pure_mcu（B线），收到：%q", raw)
	}
}

// ValidateCombo 校验触屏与后台入口的组合：触屏设备禁止连续点击 5 次。
func ValidateCombo(touch, backend string) error {
	if touch == Touch && backend == Backend5Click {
		return fmt.Errorf("触屏设备不能用连续点击 5 次入口（与游戏内点按冲突，会误触）；请改选 long_press_pin（隐藏区长按+PIN）/ physical_combo（物理键组合）/ mcu_button（MCU专用后台按钮）/ menu_combo（菜单键连击）之一")
	}
	return nil
}

// ParseSpecTouchscreen 从规格 map 取触屏并归一（平铺键优先，兼容嵌套写法）。
// 缺失返回 ""，与规格书可选字段一样的跳过语义。
func ParseSpecTouchscreen(spec map[string]any) (string, error) {
	raw := specTouchRaw(spec)
	if raw == nil {
		return "", nil
	}
	if b, ok := raw.(bool); ok {
		if b {
			return Touch, nil
		}
		return NonTouch, nil
	}
	return NormalizeTouch(fmt.Sprint(raw))
}

// ParseSpecBackendEntry 从规格 map 取后台入口并归一。
func ParseSpecBackendEntry(spec map[string]any) (string, error) {
	raw := specHardwareValue(spec, "backend_entry")
	if raw == nil {
		return "", nil
	}
	if s, ok := raw.(string); ok {
		return NormalizeBackendEntry(s)
	}
	return NormalizeBackendEntry(fmt.Sprint(raw))
}

// ParseSpecProductType 从规格 map 取产品线并归一。
func ParseSpecProductType(spec map[string]any) (string, error) {
	raw := specHardwareValue(spec, "product_type")
	if raw == nil {
		return "", nil
	}
	if s, ok := raw.(string); ok {
		return NormalizeProductType(s)
	}
	return NormalizeProductType(fmt.Sprint(raw))
}

// specTouchRaw 按平铺键 -> hardware 嵌套顺序取值触屏字段。
func specTouchRaw(spec map[string]any) any {
	for _, k := range []string{"hardware.touchscreen", "touchscreen", "touch"} {
		if v, ok := spec[k]; ok && v != nil {
			return v
		}
	}
	if hw, ok := spec["hardware"].(map[string]any); ok {
		for _, k := range []string{"touchscreen", "touch"} {
			if v, ok := hw[k]; ok && v != nil {
				return v
			}
		}
	}
	return nil
}

// specHardwareValue 按平铺键 -> hardware 嵌套顺序取值 hardware 子键。
func specHardwareValue(spec map[string]any, key string) any {
	for _, k := range []string{"hardware." + key, key} {
		if v, ok := spec[k]; ok && v != nil {
			return v
		}
	}
	if hw, ok := spec["hardware"].(map[string]any); ok {
		if v, ok := hw[key]; ok && v != nil {
			return v
		}
	}
	return nil
}

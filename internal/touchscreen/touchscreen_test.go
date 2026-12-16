package touchscreen_test

import (
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/touchscreen"
)

func TestNormalizeTouchAndBackendCombo(t *testing.T) {
	// 触屏设备禁止 5click；补长按PIN或物理键组合后通过。
	if err := touchscreen.ValidateCombo(touchscreen.Touch, touchscreen.Backend5Click); err == nil || !strings.Contains(err.Error(), "不能用连续点击 5 次") {
		t.Fatalf("touch+5click must be rejected, got %v", err)
	}
	if err := touchscreen.ValidateCombo(touchscreen.Touch, touchscreen.BackendLongPressPIN); err != nil {
		t.Fatalf("touch+long_press_pin must pass: %v", err)
	}
	if err := touchscreen.ValidateCombo(touchscreen.NonTouch, touchscreen.Backend5Click); err != nil {
		t.Fatalf("non_touch+5click must pass: %v", err)
	}
	for _, tc := range []struct{ in, want string }{
		{"触屏", touchscreen.Touch}, {"touch", touchscreen.Touch},
		{"非触屏", touchscreen.NonTouch}, {"non_touch", touchscreen.NonTouch}, {"", ""},
	} {
		got, err := touchscreen.NormalizeTouch(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeTouch(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := touchscreen.NormalizeTouch("diagonal"); err == nil || !strings.Contains(err.Error(), "是否触屏只能填") {
		t.Fatalf("invalid touch must be rejected, got %v", err)
	}
}

func TestParseSpecTouchscreenVariants(t *testing.T) {
	// bool 平铺、字符串嵌套均应归一。
	if got, err := touchscreen.ParseSpecTouchscreen(map[string]any{"hardware.touchscreen": true}); err != nil || got != touchscreen.Touch {
		t.Fatalf("bool true = %q, %v; want touch", got, err)
	}
	if got, err := touchscreen.ParseSpecTouchscreen(map[string]any{"hardware": map[string]any{"touchscreen": "非触屏"}}); err != nil || got != touchscreen.NonTouch {
		t.Fatalf("nested = %q, %v; want non_touch", got, err)
	}
	if got, err := touchscreen.ParseSpecBackendEntry(map[string]any{"hardware.backend_entry": "long_press_pin"}); err != nil || got != touchscreen.BackendLongPressPIN {
		t.Fatalf("backend = %q, %v", got, err)
	}
}

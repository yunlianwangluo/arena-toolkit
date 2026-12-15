package orientation_test

import (
	"testing"

	"github.com/gamearena/arena-toolkit/internal/orientation"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"landscape", "landscape"},
		{"LANDSCAPE", "landscape"},
		{"横屏", "landscape"},
		{"portrait", "portrait"},
		{"PORTRAIT", "portrait"},
		{"竖屏", "portrait"},
		{" portrait ", "portrait"},
	}
	for _, c := range cases {
		got, err := orientation.Normalize(c.in)
		if err != nil {
			t.Fatalf("Normalize(%q) unexpected error: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if _, err := orientation.Normalize("diagonal"); err == nil {
		t.Fatal("expected invalid orientation to error")
	}
	if _, err := orientation.Normalize("横/竖屏"); err == nil {
		t.Fatal("expected ambiguous orientation to error")
	}
}

func TestViewportAndTemplate(t *testing.T) {
	if w, h, o := orientation.Viewport("landscape"); w != 1280 || h != 720 || o != 0 {
		t.Fatalf("landscape viewport = %dx%d/%d", w, h, o)
	}
	if w, h, o := orientation.Viewport("portrait"); w != 720 || h != 1280 || o != 1 {
		t.Fatalf("portrait viewport = %dx%d/%d", w, h, o)
	}
	if orientation.FromTemplate("运动跑酷类（竖屏）") != "portrait" {
		t.Fatal("run template should infer portrait")
	}
	if orientation.FromTemplate("飞行射击类（横/竖屏）") != "" {
		t.Fatal("dual-direction template should not infer")
	}
	if orientation.FromTemplate("益智消除类") != "" {
		t.Fatal("neutral template should not infer")
	}
}

package modelviewer

import (
	"strings"
	"testing"
)

func TestHTMLReplacesEscapedTitle(t *testing.T) {
	out := string(HTML("街机<外壳>"))
	if strings.Contains(out, "__TITLE__") {
		t.Fatal("title placeholder not replaced")
	}
	if !strings.Contains(out, "街机&lt;外壳&gt;") {
		t.Fatalf("title not HTML-escaped in output: %s", out)
	}
	if strings.Contains(out, "<外壳>") {
		t.Fatal("raw user title must not appear in HTML")
	}
}

func TestHTMLDefaultTitle(t *testing.T) {
	out := string(HTML("   "))
	if !strings.Contains(out, "3D 模型预览") || strings.Contains(out, "__TITLE__") {
		t.Fatalf("default title missing: %s", out)
	}
}

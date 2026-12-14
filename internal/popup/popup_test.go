package popup

import (
	"os/exec"
	"testing"
)

func TestDims(t *testing.T) {
	tests := []struct {
		name                      string
		items, line, cap          int
		previewLine, previewCount int
		preview                   bool
		wantWidth, wantHeight     int
	}{
		// the list plus fzf's prompt and the popup's border
		{"list", 3, 10, 0, 0, 0, false, 15, 7},
		{"preview columns ignored without preview", 3, 10, 0, 30, 25, false, 15, 7},
		{"capped list", 20, 10, 8, 0, 0, false, 15, 12},
		{"cap above the item count", 3, 10, 8, 0, 0, false, 15, 7},
		// the preview adds its width; its height counts up to 10 lines
		{"preview taller than the list", 3, 10, 0, 30, 25, true, 48, 14},
		{"list taller than the preview", 12, 10, 0, 30, 2, true, 48, 16},
		{"capped list with preview", 30, 10, 5, 30, 2, true, 48, 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h := Dims(tt.items, tt.line, tt.cap, tt.previewLine, tt.previewCount, tt.preview)
			if w != tt.wantWidth || h != tt.wantHeight {
				t.Fatalf("Dims() = %dx%d, want %dx%d", w, h, tt.wantWidth, tt.wantHeight)
			}
		})
	}
}

func TestQuote(t *testing.T) {
	// What the popup's shell gets back must be exactly what went in.
	for _, s := range []string{"twin@red", "my branch", "it's", `a"b\c`, "$HOME", ""} {
		out, err := exec.Command("sh", "-c", "printf %s "+Quote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("sh got %q from Quote(%q) = %s (%v)", out, s, Quote(s), err)
		}
	}
}

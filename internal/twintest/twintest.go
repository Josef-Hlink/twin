// Package twintest holds helpers for twin's tests: keeping them off the real
// tmux server, and writing a throwaway twin config.
package twintest

import (
	"os"
	"path/filepath"
	"testing"
)

// Main runs a package's tests away from any real tmux server. Use it as
// TestMain in packages whose code can reach tmux:
//
//	func TestMain(m *testing.M) { twintest.Main(m) }
//
// tmux finds its server through $TMUX when that's set (it is, inside a tmux
// pane), otherwise through a socket in $TMUX_TMPDIR. With $TMUX gone and
// $TMUX_TMPDIR pointing at an empty temp dir, any tmux call a test makes
// finds no server: it fails instead of touching the sessions you work in.
func Main(m *testing.M) {
	dir, err := os.MkdirTemp("", "twin-test-tmux")
	if err != nil {
		panic(err)
	}
	os.Unsetenv("TMUX")
	os.Unsetenv("TWIN_CLIENT")
	os.Setenv("TMUX_TMPDIR", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Config writes twin.toml and recipes (name -> TOML body) into a temp config
// dir, points TWIN_CONFIG_DIR at it for the rest of the test, and returns the
// recipe dir. The recipe-dir line is added to twinTOML.
func Config(t *testing.T, twinTOML string, recipes map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	recipeDir := filepath.Join(dir, "recipes")
	files := map[string]string{
		filepath.Join(dir, "twin.toml"): "recipe-dir = \"" + recipeDir + "\"\n" + twinTOML,
	}
	for name, body := range recipes {
		files[filepath.Join(recipeDir, name+".toml")] = body
	}
	if err := os.MkdirAll(recipeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TWIN_CONFIG_DIR", dir)
	return recipeDir
}

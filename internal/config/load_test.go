package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// writeFile writes content to dir/name, creating dir.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Setenv("TWIN_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, want := ConfigPath(), filepath.Join(home, ".config/twin/twin.toml"); got != want {
		t.Errorf("default ConfigPath() = %q, want %q", got, want)
	}

	t.Setenv("XDG_CONFIG_HOME", "~/xdg")
	if got, want := ConfigPath(), filepath.Join(home, "xdg/twin/twin.toml"); got != want {
		t.Errorf("XDG ConfigPath() = %q, want %q", got, want)
	}

	// TWIN_CONFIG_DIR wins over XDG_CONFIG_HOME, and is the dir itself.
	t.Setenv("TWIN_CONFIG_DIR", "/etc/twin-test")
	if got, want := ConfigPath(), "/etc/twin-test/twin.toml"; got != want {
		t.Errorf("TWIN_CONFIG_DIR ConfigPath() = %q, want %q", got, want)
	}
}

func TestLoadScaffolds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "twin")
	t.Setenv("TWIN_CONFIG_DIR", dir)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// The starter config refers to its recipes through $TWIN_CONFIG_DIR,
	// which Load expands.
	if want := filepath.Join(dir, "recipes"); cfg.RecipeDir != want {
		t.Fatalf("RecipeDir = %q, want %q", cfg.RecipeDir, want)
	}
	if !slices.Equal(cfg.Active, []string{"home"}) {
		t.Fatalf("Active = %v, want [home]", cfg.Active)
	}

	// Every starter recipe loads and validates; the template isn't one.
	names, err := ListRecipes(cfg.RecipeDir)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"home", "twin"}) {
		t.Fatalf("ListRecipes() = %v, want [home twin]", names)
	}
	for _, n := range append(names, "template") {
		if _, err := LoadRecipe(cfg.RecipeDir, n); err != nil {
			t.Errorf("starter recipe %s: %v", n, err)
		}
	}

	// A second Load leaves an existing config alone.
	writeFile(t, dir, "twin.toml", "recipe-dir = \""+cfg.RecipeDir+"\"\nactive = [\"twin\"]\n")
	if cfg, err := Load(); err != nil || !slices.Equal(cfg.Active, []string{"twin"}) {
		t.Fatalf("reload: Active = %v, %v, want [twin]", cfg.Active, err)
	}
}

func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TWIN_CONFIG_DIR", dir)
	recipes := filepath.Join(dir, "missing", "recipes")
	writeFile(t, dir, "twin.toml", "recipe-dir = \""+recipes+"\"\n")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// A recipe-dir that doesn't exist yet is made, with a template in it.
	if _, err := os.Stat(TemplatePath(recipes)); err != nil {
		t.Fatalf("no template in the new recipe-dir: %v", err)
	}
	if !cfg.IsOrderedSessions() {
		t.Error("ordered-sessions should default to true")
	}
	if cfg.OptionCap() != 0 {
		t.Errorf("OptionCap() = %d, want 0 (no cap)", cfg.OptionCap())
	}
	if cfg.Ringers.Configured() {
		t.Error("no [ringers] block, but Configured() is true")
	}
	for cmd, want := range map[string]Color{
		"fr": "green", "sybau": "magenta", "pbqt": "red", "icl": "colour214",
		"ring": "blue", "unring": "yellow", "unknown": "magenta",
	} {
		if got := cfg.BorderColor(cmd); got != want {
			t.Errorf("BorderColor(%s) = %q, want %q", cmd, got, want)
		}
	}
}

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TWIN_CONFIG_DIR", dir)
	writeFile(t, dir, "twin.toml", `
recipe-dir = "`+dir+`/recipes"
active = ["twin", "dots"]
ordered-sessions = false
max-options = 7
auto-attach-to = "dots"
opener = "cat"
fr-border-color = "214"

[ringers]
names = ["red", "blue"]
dir = "/copies/{name}/{recipe}"
create = "mkcopy {name} {branch}"
remove = "rmcopy {name}"
force-remove = "rmcopy {name} --force"
enter = "copy-shell {name}"
main = "copy-shell default"
url = "https://{recipe}.{name}.example.com"

[ringers.colors]
red = "red"
`)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IsOrderedSessions() || cfg.OptionCap() != 7 || cfg.AutoAttachTo != "dots" || cfg.Opener != "cat" {
		t.Errorf("top-level settings not read: %+v", cfg)
	}
	if got := cfg.BorderColor("fr"); got != "214" {
		t.Errorf("BorderColor(fr) = %q, want 214", got)
	}
	want := Ringers{
		Names:       []string{"red", "blue"},
		Dir:         "/copies/{name}/{recipe}",
		Create:      "mkcopy {name} {branch}",
		Remove:      "rmcopy {name}",
		ForceRemove: "rmcopy {name} --force",
		Enter:       "copy-shell {name}",
		Main:        "copy-shell default",
		URL:         "https://{recipe}.{name}.example.com",
		Colors:      map[string]string{"red": "red"},
	}
	if !reflect.DeepEqual(cfg.Ringers, want) {
		t.Errorf("[ringers] = %+v\nwant %+v", cfg.Ringers, want)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TWIN_CONFIG_DIR", dir)

	writeFile(t, dir, "twin.toml", "active = [\"twin\"]\n")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "recipe-dir is not set") {
		t.Errorf("Load() without recipe-dir = %v", err)
	}

	writeFile(t, dir, "twin.toml", "recipe-dir = \n")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "twin.toml") {
		t.Errorf("Load() of broken TOML = %v, want an error naming the file", err)
	}
}

func TestLoadRecipe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	writeFile(t, dir, "app.toml", `
start-directory = "~/src/app"
url = "http://localhost:3000"

[[windows]]
name = "editor"
command = "nvim"
skip-in-ringers = true

[[windows]]
start-directory = "web"
commands = ["npm install", "npm run dev"]

[[windows]]
  [[windows.panes]]
  title = "vim"
  start-directory = "src"
  command = "nvim"

  [[windows.panes]]
  split = "down"
  size = "30%"
  split-from = 1
  focus = true
  skip-in-ringers = true
`)

	r, err := LoadRecipe(dir, "app")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "src/app"); r.StartDirectory != want {
		t.Errorf("StartDirectory = %q, want %q (~ expanded)", r.StartDirectory, want)
	}
	if r.URL != "http://localhost:3000" || len(r.Windows) != 3 {
		t.Fatalf("recipe = %+v", r)
	}
	w := r.Windows
	if w[0].Name != "editor" || w[0].Command != "nvim" || !w[0].SkipInRingers {
		t.Errorf("window 1 = %+v", w[0])
	}
	if w[1].StartDirectory != "web" || !slices.Equal(w[1].Cmds(), []string{"npm install", "npm run dev"}) {
		t.Errorf("window 2 = %+v", w[1])
	}
	if len(w[2].Panes) != 2 {
		t.Fatalf("window 3 panes = %+v", w[2].Panes)
	}
	p1, p2 := w[2].Panes[0], w[2].Panes[1]
	if p1.Title != "vim" || p1.StartDirectory != "src" || p1.Command != "nvim" {
		t.Errorf("pane 1 = %+v", p1)
	}
	if p2.Split != "down" || p2.Size != "30%" || p2.SplitFrom != 1 || !p2.Focus || !p2.SkipInRingers {
		t.Errorf("pane 2 = %+v", p2)
	}
}

func TestLoadRecipeErrors(t *testing.T) {
	dir := t.TempDir()

	if _, err := LoadRecipe(dir, "missing"); err == nil {
		t.Error("LoadRecipe() of a missing recipe succeeded")
	}

	// Validation errors name the recipe file and the window.
	writeFile(t, dir, "bad.toml", "start-directory = \"/src\"\n[[windows]]\ncommand = \"a\"\ncommands = [\"b\"]\n")
	_, err := LoadRecipe(dir, "bad")
	if err == nil || !strings.Contains(err.Error(), "bad.toml") || !strings.Contains(err.Error(), "window 1") {
		t.Errorf("LoadRecipe(bad) = %v", err)
	}

	// A value of the wrong type is caught by the decoder.
	writeFile(t, dir, "typo.toml", "start-directory = \"/src\"\n[[windows]]\ncommands = \"not a list\"\n")
	if _, err := LoadRecipe(dir, "typo"); err == nil {
		t.Error("LoadRecipe() accepted a string for commands")
	}
}

func TestListRecipes(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"twin.toml", "dots.toml", "template.toml", "notes.md"} {
		writeFile(t, dir, f, "")
	}
	if err := os.Mkdir(filepath.Join(dir, "old.toml"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := ListRecipes(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dots", "twin"}; !slices.Equal(got, want) {
		t.Fatalf("ListRecipes() = %v, want %v", got, want)
	}
	if _, err := ListRecipes(filepath.Join(dir, "nope")); err == nil {
		t.Error("ListRecipes() of a missing dir succeeded")
	}
}

func TestExpandPath(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("PROJ", "/src")
	for in, want := range map[string]string{
		"~/dev":     "/home/someone/dev",
		"$PROJ/app": "/src/app",
		"/abs":      "/abs",
		"rel/~/x":   "rel/~/x",
		"~user/x":   "~user/x", // only a leading ~/ means home
	} {
		if got := ExpandPath(in); got != want {
			t.Errorf("ExpandPath(%q) = %q, want %q", in, got, want)
		}
	}
}

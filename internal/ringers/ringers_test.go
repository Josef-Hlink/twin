package ringers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Josef-Hlink/twin/internal/config"
	"github.com/Josef-Hlink/twin/internal/twintest"
)

// The ringers code calls tmux; keep it off the real server.
func TestMain(m *testing.M) { twintest.Main(m) }

func TestSessionNames(t *testing.T) {
	if got := SessionName("twin", "red"); got != "twin@red" {
		t.Fatalf("SessionName() = %q", got)
	}
	if r, n, ok := SplitSession("twin@red"); !ok || r != "twin" || n != "red" {
		t.Fatalf("SplitSession(twin@red) = %q, %q, %v", r, n, ok)
	}
	if _, _, ok := SplitSession("twin"); ok {
		t.Fatal("a recipe session isn't a ringer")
	}
	if RecipeOf("twin@red") != "twin" || RecipeOf("dots") != "dots" {
		t.Fatal("RecipeOf()")
	}
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"red", "613", "feat-42", "a_b"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("ValidateName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-x", "a/b", "a.b", "a:b", "a@b", "a b", "it's"} {
		if ValidateName(bad) == nil {
			t.Errorf("ValidateName(%q) accepted", bad)
		}
	}
}

func TestParseTarget(t *testing.T) {
	t.Setenv("TMUX", "") // outside tmux: the recipe must be spelled out

	if r, n, err := ParseTarget("twin@red"); err != nil || r != "twin" || n != "red" {
		t.Fatalf("ParseTarget(twin@red) = %q, %q, %v", r, n, err)
	}
	if r, n, err := ParseTarget("twin@"); err != nil || r != "twin" || n != "" {
		t.Fatalf("ParseTarget(twin@) = %q, %q, %v (empty name = pick it)", r, n, err)
	}
	if _, _, err := ParseTarget("@red"); err == nil {
		t.Fatal("ParseTarget(@red) accepted a missing recipe")
	}
	if _, _, err := ParseTarget("red"); err == nil {
		t.Fatal("ParseTarget(red) outside tmux should ask for the recipe")
	}
}

func TestList(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"red/twin", "blue/twin", "green/klym", "has.dot/twin"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	recipe := config.Recipe{StartDirectory: "/src/twin"}

	// With names: those whose dir exists, in configured order.
	cfg := config.Config{Ringers: config.Ringers{
		Names:  []string{"green", "blue", "red"},
		Dir:    root + "/{name}/{recipe}",
		Create: "x",
	}}
	if got, want := List(cfg, "twin", recipe), []string{"blue", "red"}; !slices.Equal(got, want) {
		t.Fatalf("List() with names = %v, want %v", got, want)
	}
	if got, want := Free(cfg, []string{"blue", "red"}), []string{"green"}; !slices.Equal(got, want) {
		t.Fatalf("Free() = %v, want %v", got, want)
	}

	// Without names: whatever matches the dir template (and is a valid name).
	cfg.Ringers.Names = nil
	if got, want := List(cfg, "twin", recipe), []string{"blue", "red"}; !slices.Equal(got, want) {
		t.Fatalf("List() without names = %v, want %v", got, want)
	}
}

func TestDormant(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"red/twin", "blue/dots"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	recipeDir := twintest.Config(t, `
[ringers]
dir = "`+root+`/{name}/{recipe}"
create = "x"
`, map[string]string{
		"twin": `start-directory = "/src/twin"`,
		"dots": `start-directory = "/src/dots"`,
		"klym": `start-directory = "/src/klym"
[[windows]]
command = "a"
commands = ["b"]`, // invalid: skipped, not an error
	})
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RecipeDir != recipeDir {
		t.Fatalf("RecipeDir = %q, want %q", cfg.RecipeDir, recipeDir)
	}

	// No sessions run on the test's tmux server, so every ringer is dormant.
	got := Dormant(cfg, []string{"twin", "dots", "klym", "missing"})
	if want := []string{"twin@red", "dots@blue"}; !slices.Equal(got, want) {
		t.Fatalf("Dormant() = %v, want %v", got, want)
	}

	// Without a usable [ringers] there are none.
	cfg.Ringers.Create = ""
	if got := Dormant(cfg, []string{"twin"}); got != nil {
		t.Fatalf("Dormant() without [ringers] = %v", got)
	}

	// Reopen only rebuilds a ringer that exists; it never creates one.
	err = Reopen("twin@blue", true)
	if err == nil || !strings.Contains(err.Error(), `no ringer "blue"`) {
		t.Fatalf("Reopen(twin@blue) = %v", err)
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	if err := Run("pwd > where", dir); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(filepath.Join(dir, "where"))
	if err != nil {
		t.Fatal(err)
	}
	// On macOS the temp dir sits behind a symlink, so compare resolved paths.
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	want, _ := filepath.EvalSymlinks(dir)
	if got != want {
		t.Fatalf("ran in %q, want %q", got, want)
	}
	if err := Run("exit 3", dir); err == nil {
		t.Fatal("Run() hid a failing command")
	}
}

package unring

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Josef-Hlink/twin/internal/config"
	"github.com/Josef-Hlink/twin/internal/twintest"
)

func TestMain(m *testing.M) { twintest.Main(m) }

func TestParse(t *testing.T) {
	t.Setenv("TMUX", "") // outside tmux: the recipe must be spelled out

	o, err := parse([]string{"twin@red"})
	if err != nil || o.recipe != "twin" || o.name != "red" || o.force {
		t.Fatalf("parse(twin@red) = %+v, %v", o, err)
	}
	// --force goes before or after the target.
	for _, args := range [][]string{{"--force", "twin@red"}, {"twin@red", "--force"}} {
		o, err := parse(args)
		if err != nil || o.recipe != "twin" || o.name != "red" || !o.force {
			t.Fatalf("parse(%q) = %+v, %v", args, o, err)
		}
	}
	if _, err := parse([]string{"twin@red", "--forse"}); err == nil {
		t.Fatal("parse accepted an unknown flag")
	}
	if _, err := parse([]string{"twin@red", "twin@blue"}); err == nil {
		t.Fatal("parse accepted two targets")
	}
}

func TestRemoveCommand(t *testing.T) {
	r := config.Ringers{Remove: "rmcopy {name}", ForceRemove: "rmcopy {name} --force"}

	if tmpl, key, err := removeCommand(r, false); err != nil || tmpl != r.Remove || key != "remove" {
		t.Fatalf("removeCommand(force=false) = %q, %q, %v", tmpl, key, err)
	}
	if tmpl, key, err := removeCommand(r, true); err != nil || tmpl != r.ForceRemove || key != "force-remove" {
		t.Fatalf("removeCommand(force=true) = %q, %q, %v", tmpl, key, err)
	}

	// --force never falls back to remove: that one may refuse, which is
	// exactly what --force is for.
	r.ForceRemove = ""
	if _, _, err := removeCommand(r, true); err == nil {
		t.Fatal("removeCommand(force=true) without force-remove should fail")
	}
	if _, _, err := removeCommand(config.Ringers{}, false); err == nil {
		t.Fatal("removeCommand(force=false) without remove should fail")
	}
}

func TestLanding(t *testing.T) {
	tests := []struct {
		name     string
		sessions []string
		want     string
	}{
		{"the recipe's own session", []string{"dots", "twin@red", "twin"}, "twin"},
		{"else the oldest other one", []string{"twin@red", "dots", "klym"}, "dots"},
		{"else nothing: the last session", []string{"twin@red"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := landing("twin@red", "twin", tt.sessions); got != tt.want {
				t.Fatalf("landing(%v) = %q, want %q", tt.sessions, got, tt.want)
			}
		})
	}
}

// setup writes a config whose ringers of recipe "twin" live in
// <root>/<name>, makes the ringers in have, and returns root.
func setup(t *testing.T, remove string, have ...string) string {
	t.Helper()
	root := t.TempDir()
	twintest.Config(t, `
[ringers]
dir = "`+root+`/{name}"
create = "false"
remove = "`+remove+`"
`, map[string]string{"twin": `start-directory = "` + t.TempDir() + `"`})
	for _, n := range have {
		if err := os.Mkdir(filepath.Join(root, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestUnringRemoves(t *testing.T) {
	root := setup(t, "rm -r {dir}", "red", "blue")

	if err := unring(options{recipe: "twin", name: "red"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "red")); !os.IsNotExist(err) {
		t.Fatalf("remove didn't run on red's dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "blue")); err != nil {
		t.Fatalf("blue went too: %v", err)
	}
}

func TestUnringKeepsWhatRemoveRefuses(t *testing.T) {
	root := setup(t, "echo unpushed work >&2; exit 3", "red")

	err := unring(options{recipe: "twin", name: "red"})
	if err == nil || !strings.Contains(err.Error(), "remove failed") || !strings.Contains(err.Error(), "twin@red kept") {
		t.Fatalf("unring() = %v, want remove's failure", err)
	}
	if _, err := os.Stat(filepath.Join(root, "red")); err != nil {
		t.Fatalf("red's dir went: %v", err)
	}
}

func TestUnringGuards(t *testing.T) {
	root := setup(t, "rm -r {dir}", "red")

	// A name without a ringer never reaches remove.
	err := unring(options{recipe: "twin", name: "blue"})
	if err == nil || !strings.Contains(err.Error(), `no ringer "blue"`) {
		t.Fatalf("unring(blue) = %v", err)
	}

	// --force without force-remove fails before running anything.
	if err := unring(options{recipe: "twin", name: "red", force: true}); err == nil {
		t.Fatal("unring --force without force-remove succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "red")); err != nil {
		t.Fatalf("red's dir went: %v", err)
	}

	// A recipe without ringers: nothing to pick, nothing to do.
	setup(t, "rm -r {dir}")
	if err := unring(options{recipe: "twin"}); err != nil {
		t.Fatalf("unring() with no ringers = %v", err)
	}
}

package ring

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Josef-Hlink/twin/internal/config"
	"github.com/Josef-Hlink/twin/internal/twintest"
)

func TestMain(m *testing.M) { twintest.Main(m) }

func TestParse(t *testing.T) {
	o, err := parse([]string{"twin@red", "feat-1", "--no-attach"})
	if err != nil || o != (options{recipe: "twin", name: "red", branch: "feat-1", noAttach: true}) {
		t.Fatalf("parse() = %+v, %v", o, err)
	}
	if o, err := parse([]string{"twin@"}); err != nil || o.name != "" || o.branch != "" {
		t.Fatalf("parse(twin@) = %+v, %v (empty name = pick it)", o, err)
	}
	if _, err := parse([]string{"twin@red", "--attach"}); err == nil {
		t.Fatal("parse accepted an unknown flag")
	}
	if _, err := parse([]string{"twin@red", "main", "extra"}); err == nil {
		t.Fatal("parse accepted a third argument")
	}
	// Outside tmux there's no current session to take the recipe from.
	if _, err := parse(nil); err == nil {
		t.Fatal("parse() without a target outside tmux succeeded")
	}
}

func TestChoices(t *testing.T) {
	cfg := config.Config{Ringers: config.Ringers{Names: []string{"red", "green", "blue"}}}
	got := choices(cfg, []string{"blue"})
	if want := []string{"blue" + existingMark, "red", "green"}; !slices.Equal(got, want) {
		t.Fatalf("choices() = %v, want %v", got, want)
	}

	// Without fixed names only the existing ones are offered; a typed name
	// makes a new one.
	cfg.Ringers.Names = nil
	if got := choices(cfg, []string{"blue"}); !slices.Equal(got, []string{"blue"}) {
		t.Fatalf("choices() without names = %v", got)
	}
}

func TestWantsBranch(t *testing.T) {
	if !wantsBranch(config.Config{Ringers: config.Ringers{Create: "mkcopy {name} {branch}"}}) {
		t.Error("create with {branch} should want one")
	}
	if wantsBranch(config.Config{Ringers: config.Ringers{Create: "mkcopy {name}"}}) {
		t.Error("create without {branch} shouldn't ask for one")
	}
}

func TestBranches(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	// Keep the user's git config (hooks, signing) out of it.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.com")
	}
	git := func(dir string, args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// origin has main and feat; the clone has main locally and both remotely.
	root := t.TempDir()
	origin, clone := filepath.Join(root, "origin"), filepath.Join(root, "clone")
	git(root, "init", "-q", "-b", "main", origin)
	git(origin, "commit", "-q", "--allow-empty", "-m", "one")
	git(origin, "branch", "feat")
	git(root, "clone", "-q", origin, clone)
	git(clone, "branch", "local-only")

	got := branches(clone)
	slices.Sort(got)
	if want := []string{"feat", "local-only", "main"}; !slices.Equal(got, want) {
		t.Fatalf("branches() = %v, want %v (no duplicates, no HEAD)", got, want)
	}
	if got := branches(t.TempDir()); got != nil {
		t.Fatalf("branches() outside a repo = %v, want none", got)
	}
}

// setup writes a config whose ringers of recipe "twin" live in <root>/<name>
// and are made by create, and returns root and the recipe's start-directory.
func setup(t *testing.T, create string) (root, repo string) {
	t.Helper()
	root, repo = t.TempDir(), t.TempDir()
	twintest.Config(t, `
[ringers]
names = ["red", "blue"]
dir = "`+root+`/{name}"
create = "`+create+`"
remove = "false"
`, map[string]string{"twin": `start-directory = "` + repo + `"`})
	return root, repo
}

func TestRingGuards(t *testing.T) {
	root, _ := setup(t, "mkdir {dir}")

	tests := []struct {
		name    string
		wantErr string
	}{
		{"green", `"green" isn't one of [ringers] names (red, blue)`},
		{"re.d", `can't contain`},
	}
	for _, tt := range tests {
		err := ring(options{recipe: "twin", name: tt.name})
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("ring(%s) = %v, want %q", tt.name, err, tt.wantErr)
		}
	}
	// Neither got as far as create.
	if entries, _ := os.ReadDir(root); len(entries) > 0 {
		t.Fatalf("create ran: %v", entries)
	}
}

func TestRingCreateFails(t *testing.T) {
	_, repo := setup(t, "echo {name} {branch} > made; exit 3")

	err := ring(options{recipe: "twin", name: "red", branch: "feat-1"})
	if err == nil || !strings.Contains(err.Error(), "create failed") {
		t.Fatalf("ring() = %v, want create's failure", err)
	}
	// create ran in the recipe's start-directory, with the placeholders
	// filled in.
	out, err := os.ReadFile(filepath.Join(repo, "made"))
	if err != nil || string(out) != "red feat-1\n" {
		t.Fatalf("create's output = %q, %v", out, err)
	}
}

func TestRingCreateLeavesNoDir(t *testing.T) {
	setup(t, "true")
	err := ring(options{recipe: "twin", name: "red"})
	if err == nil || !strings.Contains(err.Error(), "left no") {
		t.Fatalf("ring() = %v, want a missing-dir error", err)
	}
}

func TestRingNeedsRingers(t *testing.T) {
	twintest.Config(t, "", map[string]string{"twin": `start-directory = "/src"`})
	err := ring(options{recipe: "twin", name: "red"})
	if err == nil || !strings.Contains(err.Error(), "[ringers]") {
		t.Fatalf("ring() without [ringers] = %v", err)
	}
}

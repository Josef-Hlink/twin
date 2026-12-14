package tspmo

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Josef-Hlink/twin/internal/config"
)

// recorder is a fake builder: it writes every call down as one line and
// hands out pane-ids %1, %2, ... in creation order. failOn makes the call
// whose line starts with it fail.
type recorder struct {
	calls  []string
	panes  int
	failOn string
}

func (r *recorder) do(format string, args ...any) error {
	call := fmt.Sprintf(format, args...)
	r.calls = append(r.calls, call)
	if r.failOn != "" && strings.HasPrefix(call, r.failOn) {
		return errors.New("boom")
	}
	return nil
}

func (r *recorder) pane(err error) (string, error) {
	if err != nil {
		return "", err
	}
	r.panes++
	return fmt.Sprintf("%%%d", r.panes), nil
}

func (r *recorder) NewSession(name, dir, window, shell string) (string, error) {
	return r.pane(r.do("new-session %s dir=%s name=%s shell=%s", name, dir, window, shell))
}
func (r *recorder) NewWindow(target, dir, window string) (string, error) {
	return r.pane(r.do("new-window %s dir=%s name=%s", target, dir, window))
}
func (r *recorder) SplitPane(target, dir, direction, size string) (string, error) {
	return r.pane(r.do("split %s dir=%s %s %s", target, dir, direction, size))
}
func (r *recorder) SendKeys(target, keys string) error { return r.do("send %s %s", target, keys) }
func (r *recorder) SetPaneTitle(pane, title string) error {
	return r.do("title %s %s", pane, title)
}
func (r *recorder) EnablePaneBorderStatus(pane string) error { return r.do("border-status %s", pane) }
func (r *recorder) SelectPane(pane string) error             { return r.do("select-pane %s", pane) }
func (r *recorder) SelectWindow(target string) error         { return r.do("select-window %s", target) }
func (r *recorder) SetDefaultCommand(session, shell string) error {
	return r.do("default-command %s %s", session, shell)
}
func (r *recorder) TintSession(session, color string) error {
	return r.do("tint %s %s", session, color)
}
func (r *recorder) SetUserOption(session, name, value string) error {
	return r.do("option %s %s=%s", session, name, value)
}

// record swaps the recorder in for tmux for the length of one test.
func record(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	old := tm
	tm = r
	t.Cleanup(func() { tm = old })
	return r
}

func checkCalls(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("tmux calls:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestCreateSessionWindows(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows: []config.Window{
			{Name: "editor", Command: "nvim"},
			{}, // a plain shell
			{StartDirectory: "web", Commands: []string{"npm install", "npm run dev"}},
		},
	}
	if err := CreateSession("app", recipe, Options{}); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		// the first window comes with the session; tmux numbers windows from 1
		"new-session app dir=/src/app name=editor shell=",
		"send %1 nvim",
		"new-window app:2 dir=/src/app name=",
		// a window's start-directory is relative to the recipe's
		"new-window app:3 dir=/src/app/web name=",
		"send %3 npm install",
		"send %3 npm run dev",
		"select-window app:1",
	})
}

func TestCreateSessionPanes(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows: []config.Window{{
			StartDirectory: "web",
			Panes: []config.Pane{
				{StartDirectory: "src", Command: "nvim"},
				{Split: "right", Size: "30%", Command: "lazygit"},
				{Split: "down", StartDirectory: "logs", Commands: []string{"tail -f app.log"}, Focus: true},
				{SplitFrom: 1, Split: "down"},
			},
		}},
	}
	if err := CreateSession("app", recipe, Options{}); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		// pane 1's start-directory narrows where the window opens
		"new-session app dir=/src/app/web/src name= shell=",
		"send %1 nvim",
		// later panes' dirs are relative to the window's, not to pane 1's
		"split %1 dir=/src/app/web right 30%",
		"send %2 lazygit",
		// no split-from: split the previous pane
		"split %2 dir=/src/app/web/logs down ",
		"send %3 tail -f app.log",
		"split %1 dir=/src/app/web down ",
		"select-pane %3",
		"select-window app:1",
	})
}

func TestCreateSessionFocusDefaultsToPaneOne(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows: []config.Window{
			{Command: "nvim"},
			{Panes: []config.Pane{{}, {Split: "down"}}},
		},
	}
	if err := CreateSession("app", recipe, Options{}); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		"new-session app dir=/src/app name= shell=",
		"send %1 nvim",
		"new-window app:2 dir=/src/app name=",
		"split %2 dir=/src/app down ",
		"select-pane %2",
		"select-window app:1",
	})
}

func TestCreateSessionTitles(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows: []config.Window{
			{Panes: []config.Pane{{}, {Title: "logs"}}},
			{Panes: []config.Pane{{}, {}}}, // no titles: no border status
		},
	}
	if err := CreateSession("app", recipe, Options{}); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		"new-session app dir=/src/app name= shell=",
		"split %1 dir=/src/app  ",
		"title %2 logs",
		// the border goes on through the base pane, for that window only
		"border-status %1",
		"select-pane %1",
		"new-window app:2 dir=/src/app name=",
		"split %3 dir=/src/app  ",
		"select-pane %3",
		"select-window app:1",
	})
}

func TestCreateSessionRinger(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows:        []config.Window{{}, {}},
	}
	opts := Options{Shell: "enter blue", Tint: config.Color("214"), Ringer: "blue"}
	if err := CreateSession("app@blue", recipe, opts); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		// the first pane gets the shell from new-session, the rest through
		// default-command, set before any other window exists
		"new-session app@blue dir=/src/app name= shell=enter blue",
		"default-command app@blue enter blue",
		"new-window app@blue:2 dir=/src/app name=",
		"tint app@blue colour214",
		"option app@blue @ringer=blue",
		"option app@blue @ringer-color=colour214",
		"select-window app@blue:1",
	})
}

func TestCreateSessionRingerWithoutTint(t *testing.T) {
	r := record(t)
	recipe := config.Recipe{StartDirectory: "/src/app", Windows: []config.Window{{}}}
	if err := CreateSession("app@red", recipe, Options{Ringer: "red"}); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, r.calls, []string{
		"new-session app@red dir=/src/app name= shell=",
		"option app@red @ringer=red",
		"select-window app@red:1",
	})
}

func TestCreateSessionErrors(t *testing.T) {
	recipe := config.Recipe{
		StartDirectory: "/src/app",
		Windows: []config.Window{
			{Command: "nvim"},
			{Panes: []config.Pane{{}, {Split: "down"}}},
		},
	}
	tests := []struct {
		failOn  string
		wantErr string
		last    string // the last call made: nothing runs after a failure
	}{
		{"new-session", "new-session: boom", "new-session app dir=/src/app name= shell="},
		{"send %1", "window 1: send-keys to %1: boom", "send %1 nvim"},
		{"new-window", "new-window app:2: boom", "new-window app:2 dir=/src/app name="},
		{"split", "window 2: split pane 2: boom", "split %2 dir=/src/app down "},
	}
	for _, tt := range tests {
		t.Run(tt.failOn, func(t *testing.T) {
			r := record(t)
			r.failOn = tt.failOn
			err := CreateSession("app", recipe, Options{})
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("CreateSession() error = %v, want %q", err, tt.wantErr)
			}
			if last := r.calls[len(r.calls)-1]; last != tt.last {
				t.Fatalf("last call = %q, want %q", last, tt.last)
			}
		})
	}
}

func TestMainOptions(t *testing.T) {
	recipe := config.Recipe{StartDirectory: "/src/my app"}

	cfg := config.Config{Ringers: config.Ringers{Main: "enter default {recipe} {repo}"}}
	if got, want := MainOptions(cfg, "app", recipe).Shell, "enter default app '/src/my app'"; got != want {
		t.Fatalf("MainOptions().Shell = %q, want %q", got, want)
	}
	if got := MainOptions(config.Config{}, "app", recipe); got != (Options{}) {
		t.Fatalf("MainOptions() without main = %+v, want none", got)
	}
}

func TestAttachTarget(t *testing.T) {
	cfg := config.Config{Active: []string{"app", "dots"}, AutoAttachTo: "dots"}
	if got, err := attachTarget(cfg); err != nil || got != "dots" {
		t.Fatalf("attachTarget() = %q, %v, want dots", got, err)
	}
	cfg.AutoAttachTo = "klym"
	if _, err := attachTarget(cfg); err == nil {
		t.Fatal("attachTarget() accepted an auto-attach-to outside the active list")
	}
}

package icl

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Josef-Hlink/twin/internal/config"
	"github.com/Josef-Hlink/twin/internal/tmux"
)

func noColor(string) config.Color { return "" }

// fakePanes builds panes from "session:window" labels.
func fakePanes(labels ...string) []claudePane {
	panes := make([]claudePane, len(labels))
	for i, l := range labels {
		session, win, _ := strings.Cut(l, ":")
		var w int
		fmt.Sscan(win, &w)
		panes[i] = claudePane{
			pane:  tmux.Pane{SessionName: session, WindowIndex: w},
			label: l,
			state: '-',
		}
	}
	return panes
}

func labels(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.label)
	}
	return out
}

func TestBuildRows(t *testing.T) {
	cases := []struct {
		name  string
		panes []string
		want  []string
	}{
		{"single windows", []string{"dots:1", "klym@blue:1", "klym:1", "klym@red:1", "twin@green:1"}, []string{
			"dots:1",
			"klym:1",
			"├ @blue:1",
			"└ @red:1",
			"twin", // header: twin's own session runs no claude
			"└ @green:1",
		}},
		{"several windows", []string{"dots:1", "dots:2", "klym:1", "klym:2", "klym@red:1", "klym@red:3"}, []string{
			"dots",
			"├ :1",
			"└ :2",
			"klym",
			"├ :1",
			"├ :2",
			"└ @red",
			"  ├ :1",
			"  └ :3",
		}},
		{"ringer folder mid-list", []string{"twin:1", "twin@blue:1", "twin@blue:2", "twin@red:4"}, []string{
			"twin:1",
			"├ @blue",
			"│ ├ :1",
			"│ └ :2",
			"└ @red:4",
		}},
	}
	for _, c := range cases {
		if got := labels(buildRows(fakePanes(c.panes...), noColor)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRingerColors(t *testing.T) {
	colors := config.Ringers{Colors: map[string]string{"blue": "blue", "red": "colour196"}}
	rows := buildRows(fakePanes("klym:1", "klym@blue:1", "klym@blue:2", "klym@red:1", "klym@green:1"), colors.Color)
	var got []string
	for _, r := range rows {
		got = append(got, r.label+"="+r.color)
	}
	want := []string{
		"klym:1=",
		"├ @blue=34", // the folder and its windows all take blue
		"│ ├ :1=34",
		"│ └ :2=34",
		"├ @red:1=38;5;196",
		"└ @green:1=", // no color configured: stays orange
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNavigation(t *testing.T) {
	// rows: twin (header), @green:1, dots:1, klym:1, @blue:1
	v := newView(fakePanes("twin@green:1", "dots:1", "klym:1", "klym@blue:1"), noColor)
	sel := func() string { return v.rows[v.selected].label }

	steps := []struct {
		do   func()
		want string
	}{
		{func() {}, "└ @green:1"}, // starts past the leading header
		{func() { v.move(-1) }, "└ @blue:1"},
		{func() { v.move(1) }, "└ @green:1"}, // wraps, skipping the header
		{func() { v.move(1) }, "dots:1"},
		{func() { v.moveGroup(1) }, "klym:1"},
		{func() { v.moveGroup(1) }, "└ @green:1"}, // wraps to the first recipe
		{func() { v.moveGroup(-1) }, "klym:1"},
	}
	for i, s := range steps {
		s.do()
		if got := sel(); got != s.want {
			t.Fatalf("step %d: selected %q, want %q", i, got, s.want)
		}
	}
}

func TestScroll(t *testing.T) {
	v := newView(fakePanes("a:1", "b:1", "c@x:1", "d:1"), noColor)
	// rows: a:1, b:1, c (header), @x:1, d:1
	v.selected = 4
	v.scroll(2)
	if v.top != 3 {
		t.Errorf("down to d:1: top %d, want 3", v.top)
	}
	v.selected = 3
	v.scroll(2)
	if v.top != 2 {
		t.Errorf("back up to @x:1: top %d, want 2 (its header in view)", v.top)
	}
}

// spinner is Claude's busy line as capture-pane -e returns it mid-pulse, with
// a color change glued onto the verb's ellipsis.
const spinner = "\x1b[38;5;174m·\x1b[39m \x1b[38;5;180mDilly-dallying…\x1b[38;5;174m \x1b[38;5;246m(35s · ↓ 3.0k tokens)\x1b[39m\n"

func TestDetectStateWithEscapes(t *testing.T) {
	if got := detectState(stripANSI(spinner)); got != '*' {
		t.Errorf("got %q, want busy", got)
	}
}

func TestBusyHold(t *testing.T) {
	var c claudePane
	t0 := time.Now()
	idle, menu := "> \n", "1. Yes\n2. No\n"

	steps := []struct {
		content string
		after   time.Duration
		want    byte
	}{
		{idle, 0, '-'},
		{spinner, 0, '*'},
		{idle, busyHold - time.Second, '*'}, // the hold covers a gap
		{menu, busyHold - time.Second, '&'}, // but a menu shows straight away
		{idle, busyHold, '-'},               // and the hold runs out
	}
	for i, s := range steps {
		c.update(s.content, t0.Add(s.after))
		if c.state != s.want {
			t.Fatalf("step %d: state %q, want %q", i, c.state, s.want)
		}
	}
}

func TestIsClaude(t *testing.T) {
	tests := []struct {
		args string
		want bool
	}{
		{"claude", true},
		{"claude --model opus -n demo", true},
		{"/home/u/.local/bin/claude -r", true},
		{"node /usr/local/bin/claude --continue", true},
		{"bun /opt/claude", true},
		{"tee /tmp/claude-1000/scratch/server.log", false},
		{"tail -f /home/u/.claude/projects/x/session.jsonl", false},
		{"nvim /home/u/.claude/CLAUDE.md", false},
		{"node server.js --log /tmp/claude/x.log", false},
		{"claude-monitor", false},
		{"zsh -c source /home/u/.claude/shell-snapshots/s.sh", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isClaude(tt.args); got != tt.want {
			t.Errorf("isClaude(%q) = %v, want %v", tt.args, got, tt.want)
		}
	}
}

// TestHasClaude walks fake process trees: a pane counts only when a
// process under it runs claude, not when one mentions it in its args.
func TestHasClaude(t *testing.T) {
	procs := map[int]proc{
		// pane 10: a shell running claude
		11: {ppid: 10, args: "claude --model opus"},
		// pane 20: a dev server logged through tee into a claude temp dir
		21: {ppid: 20, args: "pnpm dev"},
		22: {ppid: 21, args: "node server.js"},
		23: {ppid: 20, args: "tee /tmp/claude-1000/scratch/server.log"},
		// pane 30: tailing a transcript
		31: {ppid: 30, args: "tail -f /home/u/.claude/projects/x/session.jsonl"},
	}
	children := make(map[int][]int)
	for pid, p := range procs {
		children[p.ppid] = append(children[p.ppid], pid)
	}

	for pane, want := range map[int]bool{10: true, 20: false, 30: false} {
		if got := hasClaude(pane, procs, children); got != want {
			t.Errorf("hasClaude(pane %d) = %v, want %v", pane, got, want)
		}
	}
}

func TestFinishedAt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	write := func(path, data string) {
		path = filepath.Join(dir, path)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(data), 0o644)
	}
	write("sessions/1.json", `{"tmux":"klym:@1.%1","status":"idle","statusUpdatedAt":1000,"updatedAt":1000}`)
	write("sessions/2.json", `{"tmux":"dots:@2.%2","status":"busy","statusUpdatedAt":2000,"updatedAt":2000}`)
	// pane 3 held an older Claude that left its file behind
	write("sessions/3.json", `{"tmux":"twin:@3.%3","status":"idle","statusUpdatedAt":3000,"updatedAt":3000}`)
	write("sessions/4.json", `{"tmux":"twin:@3.%3","status":"idle","statusUpdatedAt":4000,"updatedAt":4000}`)
	write("sessions/5.json", `{"status":"idle","statusUpdatedAt":5000,"updatedAt":5000}`) // not in tmux
	write("sessions/6.json", `not json`)
	// pane 7 is done with shells still running, and its status moved on
	// after the turn ended (a local command): the transcript has the end
	write("sessions/7.json", `{"tmux":"zicht:@7.%7","sessionId":"s7","status":"shell","statusUpdatedAt":9000,"updatedAt":9000}`)
	write("projects/-home-u-zicht/s7.jsonl", strings.Join([]string{
		`{"type":"system","subtype":"turn_duration","timestamp":"1970-01-01T00:00:06Z"}`,
		`{"type":"assistant","timestamp":"1970-01-01T00:00:06.5Z"}`,
		`{"type":"system","subtype":"turn_duration","timestamp":"1970-01-01T00:00:07Z"}`,
		`{"type":"system","subtype":"local_command","timestamp":"1970-01-01T00:00:09Z"}`,
	}, "\n")+"\n")

	want := map[string]time.Time{
		"%1": time.UnixMilli(1000),
		"%3": time.UnixMilli(4000),
		"%7": time.UnixMilli(7000).UTC(),
	}
	got := finishedAt()
	for id, at := range want {
		if !got[id].Equal(at) {
			t.Errorf("pane %s: got %v, want %v", id, got[id], at)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %v, want only %v", got, want)
	}
}

func TestStateLabel(t *testing.T) {
	now := time.Date(2026, 12, 14, 20, 0, 0, 0, time.Local)
	cases := []struct {
		state  byte
		doneAt time.Time
		want   string
	}{
		{'-', now.Add(-53 * time.Second), "53s"},
		{'-', now.Add(-21 * time.Minute), "21m"},
		{'-', now.Add(-98 * time.Minute), "1h"}, // whole hours only
		{'-', now.Add(-25 * time.Hour), "1d"},
		{'-', now.Add(time.Second), "0s"}, // a clock a hair ahead
		{'-', time.Time{}, "-"},           // finish time unknown
		{'*', now, "*"},
		{'&', now, "&"},
	}
	for _, c := range cases {
		p := claudePane{state: c.state, doneAt: c.doneAt}
		if got := p.stateLabel(now); got != c.want {
			t.Errorf("state %c: got %q, want %q", c.state, got, c.want)
		}
	}
}

func TestSortByActivity(t *testing.T) {
	panes := fakePanes("dots:1", "klym:1", "klym@red:1", "twin:1", "twin@blue:1", "zicht:1")
	t0 := time.Now()
	set := func(label string, state byte, ago time.Duration) {
		for i := range panes {
			if panes[i].label == label {
				panes[i].state, panes[i].doneAt = state, t0.Add(-ago)
			}
		}
	}
	set("dots:1", '-', 3*time.Hour)
	set("klym:1", '-', 2*time.Hour)
	set("klym@red:1", '-', time.Minute) // klym ranks by its ringer
	set("twin:1", '-', time.Hour)
	set("twin@blue:1", '*', 0) // busy: twin goes on top, whole
	set("zicht:1", '&', 0)     // a menu counts as active

	v := newView(panes, noColor)
	v.move(1) // select klym:1
	v.sorted = true
	v.resort(panes)

	want := []string{"twin:1", "└ @blue:1", "zicht:1", "klym:1", "└ @red:1", "dots:1"}
	if got := labels(v.rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted: got %q, want %q", got, want)
	}
	if got := v.rows[v.selected].label; got != "klym:1" {
		t.Errorf("selection moved to %q, want it to stay on klym:1", got)
	}
	v.moveGroup(1)
	if got := v.rows[v.selected].label; got != "dots:1" {
		t.Errorf("J went to %q, want the next tree on screen, dots:1", got)
	}
	v.move(1)
	if got := v.rows[v.selected].label; got != "twin:1" {
		t.Errorf("past the bottom went to %q, want it to wrap to twin:1", got)
	}

	v.sorted = false
	v.resort(panes)
	if got := labels(v.rows); got[0] != "dots:1" || v.rows[v.selected].label != "twin:1" {
		t.Errorf("unsorted: got %q selecting %q, want recipe order still on twin:1", got, v.rows[v.selected].label)
	}
}

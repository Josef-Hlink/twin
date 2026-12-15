package icl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// claudeSession is the part of Claude Code's per-process state file
// (<config dir>/sessions/<pid>.json) that icl reads: which tmux pane the
// process runs in, its transcript, and whether it's busy.
type claudeSession struct {
	Tmux            string `json:"tmux"`      // "session:@window.%pane"
	SessionID       string `json:"sessionId"` // names the transcript
	Status          string `json:"status"`    // "busy", "idle", "shell" (done, shells still running), ...
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// claudeConfigDir is where Claude Code keeps its state, as Claude Code
// itself picks it.
func claudeConfigDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// finishedAt maps a tmux pane id ("%3") to when the Claude in it finished
// its last turn, for every Claude that isn't busy now. The time comes from
// Claude Code's own files rather than its screen, so it holds after the
// screen is wiped (an autocompact, a /clear). A pane that held several
// Claudes over time has a file for each; the most recently updated one wins.
func finishedAt() map[string]time.Time {
	dir := claudeConfigDir()
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	done := make(map[string]time.Time)
	latest := make(map[string]int64) // pane id -> updatedAt of the file used
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s claudeSession
		if json.Unmarshal(data, &s) != nil {
			continue
		}
		dot := strings.LastIndex(s.Tmux, ".")
		if dot < 0 {
			continue
		}
		id := s.Tmux[dot+1:]
		if seen, ok := latest[id]; ok && seen >= s.UpdatedAt {
			continue
		}
		latest[id] = s.UpdatedAt
		delete(done, id)
		if s.Status == "busy" {
			continue
		}
		// The status also changes without a turn (a local command, a
		// background shell ending), so the transcript's turn end comes first.
		if at := lastTurnEnd(dir, s.SessionID); !at.IsZero() {
			done[id] = at
		} else if s.StatusUpdatedAt > 0 {
			done[id] = time.UnixMilli(s.StatusUpdatedAt)
		}
	}
	return done
}

// transcriptTail is how much of a transcript's end lastTurnEnd reads:
// transcripts run to tens of megabytes, and a finished turn's end is near
// the bottom.
const transcriptTail = 64 << 10

// lastTurnEnd is when the last turn in a session's transcript
// (<config dir>/projects/<project>/<session id>.jsonl) ended: the time of
// its last turn_duration entry, which Claude Code writes as a turn ends.
// Zero when there's no transcript, or no turn end near its bottom.
func lastTurnEnd(dir, sessionID string) time.Time {
	if sessionID == "" {
		return time.Time{}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", sessionID+".jsonl"))
	if len(paths) == 0 {
		return time.Time{}
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > transcriptTail {
		f.Seek(info.Size()-transcriptTail, io.SeekStart)
	}
	tail, _ := io.ReadAll(f)

	lines := bytes.Split(tail, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte("turn_duration")) {
			continue
		}
		var entry struct {
			Subtype   string    `json:"subtype"`
			Timestamp time.Time `json:"timestamp"`
		}
		if json.Unmarshal(lines[i], &entry) == nil && entry.Subtype == "turn_duration" {
			return entry.Timestamp
		}
	}
	return time.Time{}
}

// doneLabel is what an idle agent shows in place of "-": how long ago it
// finished, in its largest whole unit only ("53s", "21m", "1h", "3d").
func doneLabel(at, now time.Time) string {
	d := max(now.Sub(at), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

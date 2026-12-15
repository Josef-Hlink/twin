package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// exact turns a session name into a target that only matches that exact
// session. A bare -t name falls back to prefix matching, so "twin" would
// resolve to "twin@blue" whenever no "twin" session exists.
func exact(name string) string {
	return "=" + name
}

// exactSession is exact for commands whose -t is a pane target (set-option,
// set-hook): there the "=" only applies to a session spelled "session:".
func exactSession(name string) string {
	return exact(name) + ":"
}

// popupClientEnv names the client a twin popup belongs to. A popup has no pane
// of its own, so inside it tmux can't tell which client is "current" and
// guesses the most recently active one; with two terminals attached that can
// be the wrong one. DisplayPopup sets it, and the client-scoped commands below
// then name their client explicitly.
const popupClientEnv = "TWIN_CLIENT"

// clientCmd builds a tmux command that acts on the current client. Inside a
// twin popup it passes the popup's client with flag ("-c" for most commands,
// "-t" for detach-client); elsewhere tmux resolves the client itself.
func clientCmd(sub, flag string, args ...string) *exec.Cmd {
	return exec.Command("tmux", slices.Concat([]string{sub}, popupClient(flag), args)...)
}

// popupClient returns flag and the popup's client inside a twin popup, and
// nothing elsewhere.
func popupClient(flag string) []string {
	if c := os.Getenv(popupClientEnv); c != "" {
		return []string{flag, c}
	}
	return nil
}

// HasSession returns true if a tmux session with the given name exists.
func HasSession(name string) bool {
	// tmux has-session exits 0 if the session exists, non-zero otherwise.
	err := exec.Command("tmux", "has-session", "-t", exact(name)).Run()
	return err == nil
}

// NewSession creates a new detached tmux session and returns the pane-id
// (e.g. "%3") of its first window's base pane.
//
// The session is sized to the destination terminal via -x/-y. Without this a
// detached session falls back to tmux's 80x24 default-size, so pane split
// percentages are computed against that tiny grid; when the session is later
// attached to a larger terminal tmux spreads the extra space across panes,
// dragging every non-50% split toward 50%. Creating at the final size keeps
// the percentages honest. Falls back to tmux's default when the size is
// unknown (e.g. stdout isn't a terminal).
// windowName, when non-empty, names the first window; tmux then disables
// automatic-rename for it, so the name sticks. shell, when non-empty, is what
// the first pane runs instead of the default shell (see SetDefaultCommand for
// every pane after it).
func NewSession(name, startDir, windowName, shell string) (string, error) {
	args := []string{"new-session", "-d", "-s", name, "-c", startDir}
	if windowName != "" {
		args = append(args, "-n", windowName)
	}
	if cols, rows := SessionSize(); cols > 0 && rows > 0 {
		args = append(args, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows))
	}
	args = append(args, "-P", "-F", "#{pane_id}")
	if shell != "" {
		args = append(args, shell)
	}
	return paneIDOf(exec.Command("tmux", args...))
}

// SetDefaultCommand makes every new window and pane in the session, including
// ones split by hand later, run shell instead of the default shell.
func SetDefaultCommand(session, shell string) error {
	return exec.Command("tmux", "set-option", "-t", exactSession(session), "default-command", shell).Run()
}

// SetUserOption sets a session's user option (name starts with @), so a
// tmux.conf can read it in formats, e.g. #{@ringer-color}.
func SetUserOption(session, name, value string) error {
	return exec.Command("tmux", "set-option", "-t", exactSession(session), name, value).Run()
}

// TintSession colors a session's status line and the pane borders of its
// windows with color (a tmux color, e.g. "red" or "colour214"), and draws
// those borders heavy. Each style keeps the global value and only overrides
// fg, so a status bar's background and the rest of its styling survive.
// Windows opened later get the same, through a session hook.
func TintSession(session, color string) error {
	for _, opt := range []string{"status-style", "status-left-style"} {
		style := tinted(globalOption("-g", opt), color)
		if err := exec.Command("tmux", "set-option", "-t", exactSession(session), opt, style).Run(); err != nil {
			return fmt.Errorf("set %s: %w", opt, err)
		}
	}
	opts := borderTint(
		globalOption("-gw", "pane-border-style"),
		globalOption("-gw", "pane-active-border-style"),
		color,
	)
	windows, err := exec.Command("tmux", "list-windows", "-t", exact(session), "-F", "#{window_id}").Output()
	if err != nil {
		return err
	}
	for _, w := range strings.Fields(string(windows)) {
		for _, o := range opts {
			if err := exec.Command("tmux", "set-option", "-w", "-t", w, o.name, o.value).Run(); err != nil {
				return fmt.Errorf("set %s: %w", o.name, err)
			}
		}
	}
	return exec.Command("tmux", "set-hook", "-t", exactSession(session), "after-new-window", hookCommand(opts)).Run()
}

type windowOption struct{ name, value string }

// borderTint is the per-window side of a tint: both border styles in color,
// heavy lines.
func borderTint(borderStyle, activeBorderStyle, color string) []windowOption {
	return []windowOption{
		{"pane-border-style", tinted(borderStyle, color)},
		{"pane-active-border-style", tinted(activeBorderStyle, color)},
		{"pane-border-lines", "heavy"},
	}
}

// hookCommand sets every option on the hook's new window, as one tmux
// command list.
func hookCommand(opts []windowOption) string {
	cmds := make([]string, len(opts))
	for i, o := range opts {
		cmds[i] = fmt.Sprintf("set-option -w %s %q", o.name, o.value)
	}
	return strings.Join(cmds, " ; ")
}

// globalOption reads a global option's value (flag is "-g" for a session
// option, "-gw" for a window option); "" when unset or unreadable.
func globalOption(flag, name string) string {
	out, err := exec.Command("tmux", "show-options", flag+"v", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// tinted appends a foreground color to a tmux style; later attributes win.
func tinted(style, color string) string {
	if style == "" || style == "default" {
		return "fg=" + color
	}
	return style + ",fg=" + color
}

// NewWindow creates a new window in an existing session and returns the pane-id
// of its base pane. target is "session:index" (e.g. "front:2"). windowName,
// when non-empty, names the window (disabling automatic-rename for it).
func NewWindow(target, startDir, windowName string) (string, error) {
	args := []string{"new-window", "-t", target, "-c", startDir}
	if windowName != "" {
		args = append(args, "-n", windowName)
	}
	args = append(args, "-P", "-F", "#{pane_id}")
	return paneIDOf(exec.Command("tmux", args...))
}

// SplitPane splits the pane identified by targetPaneID and returns the new
// pane's pane-id. direction is "down" for a stacked split (-v) or anything else
// for a side-by-side split (-h). size, when non-empty, is a tmux size such as
// "30%" (requires tmux >= 3.1); empty means an even split.
func SplitPane(targetPaneID, startDir, direction, size string) (string, error) {
	args := []string{"split-window", "-t", targetPaneID, "-c", startDir}
	if direction == "down" {
		args = append(args, "-v")
	} else {
		args = append(args, "-h")
	}
	if size != "" {
		args = append(args, "-l", size)
	}
	args = append(args, "-P", "-F", "#{pane_id}")
	return paneIDOf(exec.Command("tmux", args...))
}

// SelectPane focuses the pane identified by paneID (e.g. "%3").
func SelectPane(paneID string) error {
	return exec.Command("tmux", "select-pane", "-t", paneID).Run()
}

// SetPaneTitle sets the title of the pane identified by paneID. The title only
// renders when the window's pane-border-status option is "top" or "bottom".
func SetPaneTitle(paneID, title string) error {
	return exec.Command("tmux", "select-pane", "-t", paneID, "-T", title).Run()
}

// EnablePaneBorderStatus turns on pane borders with titles for the window
// containing paneID (-w resolves a pane target to its window).
func EnablePaneBorderStatus(paneID string) error {
	return exec.Command("tmux", "set-option", "-w", "-t", paneID,
		"pane-border-status", "top").Run()
}

// paneIDOf runs a tmux command that prints a pane-id and returns it trimmed.
func paneIDOf(cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// SendKeys sends keystrokes to a tmux target (e.g. "front:1" or a pane-id "%3").
func SendKeys(target, keys string) error {
	return exec.Command("tmux", "send-keys", "-t", target, keys, "C-m").Run()
}

// SelectWindow selects a window in a session (e.g. "front:1").
func SelectWindow(target string) error {
	return exec.Command("tmux", "select-window", "-t", target).Run()
}

// ListSessions returns the names of all running tmux sessions, sorted by
// creation time (oldest first).
func ListSessions() ([]string, error) {
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_created} #{session_name}").Output()
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, nil
	}

	lines := strings.Split(raw, "\n")
	sort.Strings(lines) // timestamp prefix ensures chronological order

	names := make([]string, len(lines))
	for i, line := range lines {
		_, name, _ := strings.Cut(line, " ")
		names[i] = name
	}
	return names, nil
}

// CurrentSession returns the name of the currently attached tmux session.
func CurrentSession() (string, error) {
	out, err := clientCmd("display-message", "-c", "-p", "#{session_name}").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// SwitchClient switches the current tmux client to the named session.
func SwitchClient(name string) error {
	return clientCmd("switch-client", "-c", "-t", exact(name)).Run()
}

// ListWindows returns the windows in a session, formatted as "index:name"
// with tmux flags (e.g. * for active, - for last).
func ListWindows(session string) ([]string, error) {
	out, err := exec.Command("tmux", "list-windows", "-t", exact(session),
		"-F", "#{window_index}:#{window_name}#{window_flags}").Output()
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, nil
	}
	return strings.Split(raw, "\n"), nil
}

// PopupAnchor controls where a popup is positioned on screen.
type PopupAnchor int

const (
	PopupTopLeft PopupAnchor = iota // flush top-left, row 0 stays visible
	PopupCenter                     // centered on screen
)

// DisplayPopup opens a tmux popup at the given anchor position, on the
// current client, and pins the popup's own tmux calls to that client.
func DisplayPopup(anchor PopupAnchor, title string, width, height int, style, command string) error {
	clientW, clientH, _ := ClientSize()
	var pin []string
	if tty, err := ClientTTY(); err == nil && tty != "" {
		pin = []string{"-c", tty, "-e", popupClientEnv + "=" + tty}
	}

	// tmux refuses a popup bigger than the client ("height too large"), so
	// shrink it to fit; fzf scrolls through whatever no longer fits. One row
	// stays free so the top-left popup leaves row 0 visible.
	if clientW > 0 && clientH > 1 {
		width, height = min(width, clientW), min(height, clientH-1)
	}

	var x, y int
	switch anchor {
	case PopupTopLeft:
		x = 0
		y = height + 1
	case PopupCenter:
		x = (clientW - width) / 2
		y = (clientH + height) / 2
	}

	out, err := exec.Command("tmux", slices.Concat([]string{"display-popup"}, pin, []string{
		"-T", title,
		"-x", strconv.Itoa(x),
		"-y", strconv.Itoa(y),
		"-w", strconv.Itoa(width),
		"-h", strconv.Itoa(height),
		"-S", style,
		"-E", command,
	})...).CombinedOutput()
	if msg := strings.TrimSpace(string(out)); err != nil && msg != "" {
		return fmt.Errorf("display-popup: %s", msg)
	}
	return err
}

// InTmux returns true if the current process is running inside tmux.
func InTmux() bool {
	return os.Getenv("TMUX") != ""
}

// AttachSession attaches the terminal to the named tmux session.
// Stdin/stdout/stderr are connected so tmux takes over the terminal.
func AttachSession(name string) error {
	cmd := exec.Command("tmux", "attach-session", "-t", exact(name))
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Pane represents a single tmux pane.
type Pane struct {
	ID          string // tmux's own pane id, "%3"
	SessionName string
	WindowIndex int
	WindowName  string
	PaneIndex   int
	PanePID     int
	Command     string
	Target      string // "session:window.pane"
}

// ListAllPanes returns every pane across all tmux sessions.
func ListAllPanes() ([]Pane, error) {
	out, err := exec.Command("tmux", "list-panes", "-a",
		"-F", "#{session_name}\t#{window_index}\t#{window_name}\t#{pane_index}\t#{pane_pid}\t#{pane_current_command}\t#{pane_id}").Output()
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, nil
	}

	var panes []Pane
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			continue
		}
		wIdx, _ := strconv.Atoi(fields[1])
		pIdx, _ := strconv.Atoi(fields[3])
		pid, _ := strconv.Atoi(fields[4])
		panes = append(panes, Pane{
			ID:          fields[6],
			SessionName: fields[0],
			WindowIndex: wIdx,
			WindowName:  fields[2],
			PaneIndex:   pIdx,
			PanePID:     pid,
			Command:     fields[5],
			Target:      fmt.Sprintf("%s:%d.%d", fields[0], wIdx, pIdx),
		})
	}
	return panes, nil
}

// CapturePane captures the visible content of a tmux pane, preserving ANSI escape sequences.
func CapturePane(target string) (string, error) {
	out, err := exec.Command("tmux", "capture-pane", "-t", target, "-p", "-e").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ClientSize returns the width and height of the current tmux client.
func ClientSize() (width, height int, err error) {
	out, err := clientCmd("display-message", "-c", "-p", "#{client_width}\t#{client_height}").Output()
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Split(strings.TrimSpace(string(out)), "\t")
	if len(fields) < 2 {
		return 0, 0, fmt.Errorf("unexpected output: %s", out)
	}
	w, _ := strconv.Atoi(fields[0])
	h, _ := strconv.Atoi(fields[1])
	return w, h, nil
}

// SessionSize returns the columns and rows a new detached session should be
// created at so that pane split percentages match the terminal it ends up on.
// Inside tmux it uses the current client (we'll switch-client into the new
// session); outside tmux it measures stdout directly (we'll attach into it).
// Returns (0, 0) when the size can't be determined, leaving tmux's default.
func SessionSize() (cols, rows int) {
	if InTmux() {
		if w, h, err := ClientSize(); err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	return terminalSize()
}

// terminalSize asks the kernel for the size of the terminal on stdout via the
// TIOCGWINSZ ioctl. Returns (0, 0) when stdout isn't a terminal (e.g. a pipe).
func terminalSize() (cols, rows int) {
	var ws struct {
		Row, Col, Xpixel, Ypixel uint16
	}
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		os.Stdout.Fd(),
		uintptr(syscall.TIOCGWINSZ),
		uintptr(unsafe.Pointer(&ws)),
	)
	if errno != 0 {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

// DisplayMessage shows msg on the current client's status line for a few
// seconds.
func DisplayMessage(msg string) error {
	return clientCmd("display-message", "-c", "-d", "3000", escapeFormat(msg)).Run()
}

// SwitchAndKill moves the current client to session `to`, shows msg there,
// and kills session `kill`. It's a single tmux invocation (commands chained
// with ";"), so the server finishes it even when the caller runs inside the
// session being killed and dies with it.
func SwitchAndKill(to, kill, msg string) error {
	return exec.Command("tmux", slices.Concat(
		[]string{"switch-client"}, popupClient("-c"), []string{"-t", exact(to), ";"},
		[]string{"display-message"}, popupClient("-c"), []string{"-d", "3000", escapeFormat(msg), ";"},
		[]string{"kill-session", "-t", exact(kill)},
	)...).Run()
}

// escapeFormat keeps msg literal in display-message, which reads # as the
// start of a format and runs the whole thing through strftime, so % as well.
func escapeFormat(msg string) string {
	return strings.NewReplacer("#", "##", "%", "%%").Replace(msg)
}

// KillSession kills a single tmux session by name.
func KillSession(name string) error {
	return exec.Command("tmux", "kill-session", "-t", exact(name)).Run()
}

// ClientTTY returns the TTY of the current tmux client (e.g. "/dev/ttys001").
func ClientTTY() (string, error) {
	out, err := clientCmd("display-message", "-c", "-p", "#{client_tty}").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ClientPID returns the PID of the process that launched the tmux client
// (typically the parent shell).
func ClientPID() (string, error) {
	out, err := clientCmd("display-message", "-c", "-p", "#{client_pid}").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// DetachClient detaches the current tmux client, returning control to the
// parent terminal.
func DetachClient() error {
	return clientCmd("detach-client", "-t").Run()
}

// KillServer kills the tmux server, terminating all sessions.
func KillServer() error {
	return exec.Command("tmux", "kill-server").Run()
}

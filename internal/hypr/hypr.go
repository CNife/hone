package hypr

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cnife/hone/internal/config"
)

const (
	AppID        = "io.cnife.hone"
	keyHoldDelay = 50 * time.Millisecond
)

var ErrNoSelection = errors.New("no text selected")

type WorkspaceRef struct {
	ID int `json:"id"`
}

type Monitor struct {
	ID              int          `json:"id"`
	Name            string       `json:"name"`
	X               int          `json:"x"`
	Y               int          `json:"y"`
	Width           int          `json:"width"`
	Height          int          `json:"height"`
	Scale           float64      `json:"scale"`
	Transform       int          `json:"transform"`
	Reserved        [4]int       `json:"reserved"`
	Focused         bool         `json:"focused"`
	ActiveWorkspace WorkspaceRef `json:"activeWorkspace"`
}

func (m Monitor) LogicalSize() (int, int) {
	scale := m.Scale
	if scale <= 0 {
		scale = 1
	}
	w, h := float64(m.Width), float64(m.Height)
	if m.Transform%2 == 1 {
		w, h = h, w
	}
	return int(math.Round(w / scale)), int(math.Round(h / scale))
}

func (m Monitor) WorkArea() (x, y, w, h int) {
	lw, lh := m.LogicalSize()
	x = m.X + m.Reserved[0]
	y = m.Y + m.Reserved[1]
	w = lw - m.Reserved[0] - m.Reserved[2]
	h = lh - m.Reserved[1] - m.Reserved[3]
	return x, y, max(w, 1), max(h, 1)
}

type ActiveWindow struct {
	Address    string       `json:"address"`
	Class      string       `json:"class"`
	Monitor    int          `json:"monitor"`
	Workspace  WorkspaceRef `json:"workspace"`
	Tags       []string     `json:"tags"`
	IsTerminal bool         `json:"-"`
}

type Client struct {
	Address   string       `json:"address"`
	Class     string       `json:"class"`
	PID       int          `json:"pid"`
	Mapped    bool         `json:"mapped"`
	Floating  bool         `json:"floating"`
	At        [2]int       `json:"at"`
	Size      [2]int       `json:"size"`
	Monitor   int          `json:"monitor"`
	Workspace WorkspaceRef `json:"workspace"`
}

type ClipboardBackup struct {
	Empty bool
	MIME  string
	Data  []byte
}

type Selection struct {
	Text   string
	Backup ClipboardBackup
}

func IsTerminal(tags []string) bool {
	for _, tag := range tags {
		if strings.TrimSuffix(strings.TrimSpace(tag), "*") == "terminal" {
			return true
		}
	}
	return false
}

func FindMonitorForWindow(win ActiveWindow, monitors []Monitor) (Monitor, bool) {
	if len(monitors) == 0 {
		return Monitor{}, false
	}
	if win.Address != "" {
		for _, m := range monitors {
			if m.ID == win.Monitor {
				return m, true
			}
		}
	}
	for _, m := range monitors {
		if m.Focused {
			return m, true
		}
	}
	return monitors[0], true
}

func ComputeWindowSize(charCount int, mon Monitor) (int, int) {
	w, h := 640, 260
	switch {
	case charCount > 800:
		w, h = 880, 520
	case charCount > 200:
		w, h = 760, 380
	}
	_, _, aw, ah := mon.WorkArea()
	maxW := int(math.Floor(float64(aw) * 0.75))
	maxH := int(math.Floor(float64(ah) * 0.60))
	if maxW > 0 && w > maxW {
		w = maxW
	}
	if maxH > 0 && h > maxH {
		h = maxH
	}
	return max(w, 320), max(h, 180)
}

func ComputeCenteredPosition(mon Monitor, winW, winH int) (int, int) {
	ax, ay, aw, ah := mon.WorkArea()
	return ax + (aw-winW)/2, ay + (ah-winH)/2
}

func FindMappedClient(clients []Client, appID string, pid int) (Client, bool) {
	for _, c := range clients {
		if !c.Mapped || c.Class != appID {
			continue
		}
		if pid > 0 && c.PID != pid {
			continue
		}
		return c, true
	}
	return Client{}, false
}

func IsWindowAt(c Client, x, y, w, h, tol int) bool {
	return absInt(c.At[0]-x) <= tol &&
		absInt(c.At[1]-y) <= tol &&
		absInt(c.Size[0]-w) <= tol &&
		absInt(c.Size[1]-h) <= tol
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func QueryActiveWindow() (ActiveWindow, error) {
	out, err := exec.Command("hyprctl", "activewindow", "-j").Output()
	if err != nil {
		return ActiveWindow{}, fmt.Errorf("hyprctl activewindow: %w", err)
	}
	var w ActiveWindow
	if err := json.Unmarshal(out, &w); err != nil {
		return ActiveWindow{}, fmt.Errorf("parse activewindow: %w", err)
	}
	w.IsTerminal = IsTerminal(w.Tags)
	return w, nil
}

func QueryClients() ([]Client, error) {
	out, err := exec.Command("hyprctl", "clients", "-j").Output()
	if err != nil {
		return nil, fmt.Errorf("hyprctl clients: %w", err)
	}
	var clients []Client
	if err := json.Unmarshal(out, &clients); err != nil {
		return nil, fmt.Errorf("parse clients: %w", err)
	}
	return clients, nil
}

func QueryMonitors() ([]Monitor, error) {
	out, err := exec.Command("hyprctl", "monitors", "-j").Output()
	if err != nil {
		return nil, fmt.Errorf("hyprctl monitors: %w", err)
	}
	var monitors []Monitor
	if err := json.Unmarshal(out, &monitors); err != nil {
		return nil, fmt.Errorf("parse monitors: %w", err)
	}
	return monitors, nil
}

func SendKeyState(mods, key string) error {
	downExpr := fmt.Sprintf(`hl.dsp.send_key_state({ mods = %q, key = %q, state = "down" })`, mods, key)
	if err := hyprDispatch(downExpr); err != nil {
		return err
	}
	time.Sleep(keyHoldDelay)
	upExpr := fmt.Sprintf(`hl.dsp.send_key_state({ mods = %q, key = %q, state = "up" })`, mods, key)
	return hyprDispatch(upExpr)
}

func FocusWindow(address string) error {
	if address == "" {
		return nil
	}
	expr := fmt.Sprintf(`hl.dsp.focus({ window = %q })`, "address:"+address)
	return hyprDispatch(expr)
}

func UniversalPaste() error {
	return hyprDispatch("o.universal_paste")
}

func MoveWindowToWorkspace(address string, workspaceID int) error {
	if address == "" || workspaceID <= 0 {
		return nil
	}
	target := "address:" + address
	expr := fmt.Sprintf(`hl.dsp.window.move({ workspace = %q, follow = false, window = %q })`, fmt.Sprintf("%d", workspaceID), target)
	return hyprDispatch(expr)
}

func PositionWindow(address string, x, y, w, h int) error {
	if address == "" {
		return errors.New("empty window address")
	}
	target := "address:" + address
	resizeExpr := fmt.Sprintf(`hl.dsp.window.resize({ x = %d, y = %d, relative = false, window = %q })`, w, h, target)
	moveExpr := fmt.Sprintf(`hl.dsp.window.move({ x = %d, y = %d, relative = false, window = %q })`, x, y, target)
	if err := hyprDispatch(resizeExpr); err != nil {
		return err
	}
	return hyprDispatch(moveExpr)
}

func hyprDispatch(expr string) error {
	out, err := exec.Command("hyprctl", "dispatch", expr).CombinedOutput()
	if err != nil {
		return fmt.Errorf("hyprctl dispatch %s: %w (%s)", expr, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func CaptureSelection(target ActiveWindow, cfg config.PasteConfig) (Selection, error) {
	backup := BackupClipboard()
	sentinel := newSentinel()
	if err := WriteClipboardText(sentinel); err != nil {
		return Selection{}, fmt.Errorf("write sentinel: %w", err)
	}

	mods := "CTRL"
	if target.IsTerminal {
		mods = "CTRL SHIFT"
	}
	if err := SendKeyState(mods, "C"); err != nil {
		RestoreClipboard(backup)
		return Selection{}, err
	}

	deadline := time.Now().Add(time.Duration(cfg.CopyTimeoutMs) * time.Millisecond)
	var captured string
	for {
		text, err := ReadClipboardText()
		if err == nil && text != sentinel {
			captured = text
			break
		}
		if time.Now().After(deadline) {
			RestoreClipboard(backup)
			return Selection{}, ErrNoSelection
		}
		time.Sleep(15 * time.Millisecond)
	}

	RestoreClipboard(backup)
	if strings.TrimSpace(captured) == "" || !utf8.ValidString(captured) {
		return Selection{}, ErrNoSelection
	}
	return Selection{Text: captured, Backup: backup}, nil
}

func ApplyReplacement(target ActiveWindow, text string, selectAll bool, backup ClipboardBackup, cfg config.PasteConfig) error {
	if err := FocusWindow(target.Address); err != nil {
		return err
	}
	time.Sleep(40 * time.Millisecond)

	if err := WriteClipboardText(text); err != nil {
		return fmt.Errorf("write replacement: %w", err)
	}

	if selectAll && !target.IsTerminal {
		if err := SendKeyState("CTRL", "A"); err != nil {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}

	if err := UniversalPaste(); err != nil {
		return err
	}

	delay := time.Duration(cfg.RestoreDelayMs) * time.Millisecond
	go func() {
		time.Sleep(delay)
		RestoreClipboard(backup)
	}()
	return nil
}

func BackupClipboard() ClipboardBackup {
	typesOut, err := exec.Command("wl-paste", "--list-types").Output()
	if err != nil {
		return ClipboardBackup{Empty: true}
	}
	lines := strings.Fields(string(typesOut))
	if len(lines) == 0 {
		return ClipboardBackup{Empty: true}
	}

	mime := pickPreferredMIME(lines)
	data, err := exec.Command("wl-paste", "--no-newline", "--type", mime).Output()
	if err != nil {
		return ClipboardBackup{Empty: true}
	}
	return ClipboardBackup{MIME: mime, Data: data}
}

func pickPreferredMIME(mimes []string) string {
	for _, m := range mimes {
		if m == "text/plain;charset=utf-8" || m == "text/plain" {
			return m
		}
	}
	for _, m := range mimes {
		if strings.HasPrefix(m, "image/") {
			return m
		}
	}
	return mimes[0]
}

func RestoreClipboard(backup ClipboardBackup) {
	if backup.Empty {
		_ = exec.Command("wl-copy", "--clear").Run()
		return
	}
	cmd := exec.Command("wl-copy", "--type", backup.MIME)
	cmd.Stdin = bytes.NewReader(backup.Data)
	_ = cmd.Run()
}

func ReadClipboardText() (string, error) {
	out, err := exec.Command("wl-paste", "--no-newline").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func WriteClipboardText(text string) error {
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func Notify(summary, body string) {
	_ = exec.Command("notify-send", "-a", "hone", summary, body).Run()
}

func newSentinel() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "__hone_sentinel_" + hex.EncodeToString(b[:]) + "__"
}

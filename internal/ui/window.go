package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/cnife/hone/internal/config"
	"github.com/cnife/hone/internal/hypr"
	"github.com/cnife/hone/internal/llm"
	"github.com/cnife/hone/internal/polish"
)

type App struct {
	cfg config.Config
}

func NewApp(cfg config.Config) *App {
	return &App{cfg: cfg}
}

func SetProgramName(appID string) {
	lib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	var setPrgname func(name string)
	purego.RegisterLibFunc(&setPrgname, lib, "g_set_prgname")
	setPrgname(appID)
}

func (a *App) Run(startIPC func(triggerFn func(done func()))) error {
	SetProgramName(hypr.AppID)
	mygo.App.SetName("hone")
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		startIPC(a.HandleTrigger)
	})
	return mygo.App.Run()
}

func (a *App) HandleTrigger(done func()) {
	var once sync.Once
	release := func() { once.Do(done) }

	target, err := hypr.QueryActiveWindow()
	if err != nil {
		hypr.Notify("hone", fmt.Sprintf("读取活跃窗口失败：%v", err))
		release()
		return
	}

	monitors, monErr := hypr.QueryMonitors()
	sel, err := hypr.CaptureSelection(target, a.cfg.Paste)
	if err != nil {
		if errors.Is(err, hypr.ErrNoSelection) {
			hypr.Notify("hone", "未选中文本")
		} else {
			hypr.Notify("hone", fmt.Sprintf("读取选区失败：%v", err))
		}
		release()
		return
	}

	charCount := utf8.RuneCountInString(sel.Text)
	winW, winH := 760, 380
	posX, posY := 0, 0
	hasPos := false
	if monErr == nil {
		if mon, ok := hypr.FindMonitorForWindow(target, monitors); ok {
			winW, winH = hypr.ComputeWindowSize(charCount, mon)
			posX, posY = hypr.ComputeCenteredPosition(mon, winW, winH)
			hasPos = true
		}
	}

	a.OpenSession(target, sel, winW, winH, posX, posY, hasPos, release)
}

func (a *App) OpenSession(target hypr.ActiveWindow, sel hypr.Selection, winW, winH, posX, posY int, hasPos bool, release func()) {
	sess := &session{
		cfg:     a.cfg,
		target:  target,
		sel:     sel,
		winW:    winW,
		winH:    winH,
		posX:    posX,
		posY:    posY,
		hasPos:  hasPos,
		release: release,
	}

	mygo.RunOnMain(sess.open)
}

type session struct {
	cfg     config.Config
	target  hypr.ActiveWindow
	sel     hypr.Selection
	winW    int
	winH    int
	posX    int
	posY    int
	hasPos  bool
	release func()

	mu         sync.Mutex
	win        *mygo.Window
	cancel     context.CancelFunc
	closing    bool
	ready      bool
	polished   string
	diff       *editor.DiffState
	statusText *ui.Signal[string]
	warnText   *ui.Signal[string]
	errText    *ui.Signal[string]
	footerText *ui.Signal[string]
}

func (sess *session) open() {
	sess.diff = &editor.DiffState{
		Old:             editor.NewBuffer(forDiffDisplay(sess.sel.Text)),
		New:             editor.NewBuffer(""),
		Layout:          editor.DiffSplit,
		Inline:          editor.DiffInlineChar,
		Wrap:            true,
		ExpandUnchanged: true,
		NoLineNumbers:   true,
		Editable:        false,
		ScrollPastEnd:   false,
	}
	sess.statusText = ui.NewSignal("整理中…")
	sess.warnText = ui.NewSignal("")
	sess.errText = ui.NewSignal("")
	footer := "[Enter] 替换    [Ctrl+Enter] 全选替换    [Ctrl+C] 仅复制    [R] 重试    [Esc] 取消"
	if sess.target.IsTerminal {
		footer = "[Enter] 替换    [Ctrl+C] 仅复制    [R] 重试    [Esc] 取消"
	}
	sess.footerText = ui.NewSignal(footer)

	opts := mygo.WindowOptions{
		Title:           "hone",
		Width:           sess.winW,
		Height:          sess.winH,
		MinWidth:        480,
		MinHeight:       220,
		DisableMinimize: true,
		DisableMaximize: true,
		Content:         ui.View(sess.render),
	}
	if sess.hasPos {
		opts.Position = &mygo.Point{X: sess.posX, Y: sess.posY}
	}
	placeCtx, placeCancel := context.WithCancel(context.Background())

	w := mygo.NewWindow(opts)
	sess.win = w
	w.OnClosed(func() {
		placeCancel()
		sess.stopRequest()
		sess.release()
	})
	w.Focus()
	if sess.hasPos {
		go placeWindow(placeCtx, hypr.AppID, os.Getpid(), sess.target.Workspace.ID, sess.posX, sess.posY, sess.winW, sess.winH)
	}

	sess.startPolish()
}

func placeWindow(ctx context.Context, appID string, pid, workspaceID, x, y, w, h int) {
	const (
		pollInterval = 20 * time.Millisecond
		maxPolls     = 75
		maxMoves     = 3
		posTolerance = 4
	)

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	moves := 0
	for range maxPolls {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		clients, err := hypr.QueryClients()
		if err != nil {
			continue
		}
		client, ok := hypr.FindMappedClient(clients, appID, pid)
		if !ok {
			continue
		}
		onTargetWS := workspaceID <= 0 || client.Workspace.ID == workspaceID
		if onTargetWS && hypr.IsWindowAt(client, x, y, w, h, posTolerance) {
			return
		}
		if moves >= maxMoves {
			return
		}
		if !onTargetWS {
			_ = hypr.MoveWindowToWorkspace(client.Address, workspaceID)
		}
		if err := hypr.PositionWindow(client.Address, x, y, w, h); err == nil {
			moves++
		}
	}
}

func (sess *session) render() {
	ui.Shortcut(0, ui.KeyEscape, sess.cancelClose)
	ui.Shortcut(0, ui.KeyEnter, func() { sess.apply(false) })
	ui.Shortcut(ui.Ctrl, ui.KeyEnter, func() {
		if !sess.target.IsTerminal {
			sess.apply(true)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyC, sess.copyOnly)
	ui.Shortcut(0, ui.KeyR, sess.retry)

	barStyle := s.Of(
		s.Width(s.Fill),
		s.Padding(8, 12),
		s.Background(s.Palette.Surface),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	)
	headerBorder := s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	footerBorder := s.Of(s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
	colHeaderStyle := s.Of(
		s.Width(s.Fill),
		s.Padding(4, 12),
		s.Background(s.Palette.Background),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
		s.Gap(12),
	)
	labelMuted := s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background))).Children(func() {
		ui.Row().Style(barStyle, headerBorder).Children(func() {
			ui.Text("hone").Style(s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text)))
			ui.Row().Style(s.Of(s.Gap(10), s.Align(s.Center), s.Shrink(1))).Children(func() {
				ui.Text(sess.warnText).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Warning)))
				ui.Text(sess.errText).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Danger)))
				ui.Text(sess.statusText).Style(labelMuted)
			})
		})

		ui.Row().Style(colHeaderStyle).Children(func() {
			ui.Text("原文（只读）").Style(s.Of(s.Grow(1), s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
			ui.Text("整理后（只读）").Style(s.Of(s.Grow(1), s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
		})

		editor.DiffView(sess.diff).Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)))

		ui.Row().Style(barStyle, footerBorder).Children(func() {
			ui.Text(sess.footerText).Style(labelMuted)
		})
	})
}

func (sess *session) startPolish() {
	sess.stopRequest()

	apiKey, err := config.ResolveAPIKey(sess.cfg.API)
	if err != nil {
		sess.mu.Lock()
		sess.ready = false
		sess.polished = ""
		sess.mu.Unlock()
		sess.statusText.Set("配置缺失")
		sess.warnText.Set("")
		sess.errText.Set(fmt.Sprintf("缺少环境变量 %s", sess.cfg.API.APIKeyEnv))
		sess.diff.New.Reset("")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	sess.mu.Lock()
	sess.cancel = cancel
	sess.ready = false
	sess.polished = ""
	sess.mu.Unlock()

	sess.statusText.Set("整理中…")
	sess.warnText.Set("")
	sess.errText.Set("")
	sess.diff.New.Reset("")

	client := llm.NewClient(
		sess.cfg.API.BaseURL,
		sess.cfg.API.Model,
		apiKey,
		sess.cfg.API.ReasoningEffort,
		time.Duration(sess.cfg.API.TimeoutSec)*time.Second,
	)

	go func() {
		res, err := polish.Run(ctx, client, sess.sel.Text, sess.cfg.Chunk, func(p polish.Progress) {
			mygo.RunOnMain(func() {
				if ctx.Err() != nil {
					return
				}
				if p.ChunkTotal > 1 {
					sess.statusText.Set(fmt.Sprintf("整理中 %d/%d 段…", p.ChunkIndex, p.ChunkTotal))
				}
				sess.diff.New.Reset(forDiffDisplay(p.AccumText))
			})
		})
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				sess.mu.Lock()
				sess.ready = false
				sess.mu.Unlock()
				sess.statusText.Set("失败")
				sess.errText.Set(err.Error())
				return
			}
			sess.mu.Lock()
			sess.ready = true
			sess.polished = res.Polished
			sess.mu.Unlock()

			sess.diff.New.Reset(forDiffDisplay(res.Polished))
			sess.statusText.Set(formatStats(res))
			sess.warnText.Set(formatWarning(res.Report))
		})
	}()
}

func (sess *session) stopRequest() {
	sess.mu.Lock()
	cancel := sess.cancel
	sess.cancel = nil
	sess.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (sess *session) retry() {
	sess.startPolish()
}

func (sess *session) cancelClose() {
	sess.mu.Lock()
	if sess.closing {
		sess.mu.Unlock()
		return
	}
	sess.closing = true
	w := sess.win
	sess.mu.Unlock()
	sess.stopRequest()
	if w != nil {
		w.Close()
	}
}

func (sess *session) copyOnly() {
	sess.mu.Lock()
	ready := sess.ready
	text := sess.polished
	if sess.closing || !ready || text == "" {
		sess.mu.Unlock()
		return
	}
	sess.closing = true
	w := sess.win
	sess.mu.Unlock()

	if err := hypr.WriteClipboardText(text); err != nil {
		hypr.Notify("hone", fmt.Sprintf("复制失败：%v", err))
	} else {
		hypr.Notify("hone", "已复制整理结果")
	}
	if w != nil {
		w.Close()
	}
}

func (sess *session) apply(selectAll bool) {
	sess.mu.Lock()
	ready := sess.ready
	text := sess.polished
	if sess.closing || !ready || text == "" {
		sess.mu.Unlock()
		return
	}
	sess.closing = true
	w := sess.win
	target := sess.target
	backup := sess.sel.Backup
	pasteCfg := sess.cfg.Paste
	sess.mu.Unlock()

	if w != nil {
		w.Close()
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		if err := hypr.ApplyReplacement(target, text, selectAll, backup, pasteCfg); err != nil {
			hypr.Notify("hone", fmt.Sprintf("替换失败：%v", err))
		}
	}()
}

func formatStats(res polish.Result) string {
	return fmt.Sprintf(
		"%d → %d 字 · 改动 %.0f%% · %.1fs",
		res.Report.OrigChars,
		res.Report.NewChars,
		res.Report.ChangedRatio*100,
		res.Elapsed.Seconds(),
	)
}

func formatWarning(r polish.Report) string {
	var parts []string
	if len(r.MissingNumbers) > 0 {
		parts = append(parts, "缺失数字 "+strings.Join(r.MissingNumbers, ","))
	}
	if r.LengthDropAlert {
		parts = append(parts, fmt.Sprintf("缩减 %.0f%%", r.LengthDropRatio*100))
	}
	if len(parts) == 0 {
		return ""
	}
	return "⚠ " + strings.Join(parts, " · ")
}

func forDiffDisplay(text string) string {
	if text == "" || strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}

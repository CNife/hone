package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cnife/hone/internal/config"
	"github.com/cnife/hone/internal/hypr"
	"github.com/cnife/hone/internal/ipc"
	"github.com/cnife/hone/internal/llm"
	"github.com/cnife/hone/internal/polish"
)

type capturedRequest struct {
	Model           string        `json:"model"`
	Stream          bool          `json:"stream"`
	ReasoningEffort string        `json:"reasoning_effort"`
	Messages        []llm.Message `json:"messages"`
}

func writeSSEDelta(w http.ResponseWriter, flusher http.Flusher, content string) {
	chunk := map[string]any{
		"choices": []map[string]any{
			{
				"delta": map[string]any{
					"content": content,
				},
			},
		},
	}
	b, _ := json.Marshal(chunk)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
	flusher.Flush()
}

func TestShortTextStreamingEndToEnd(t *testing.T) {
	var gotAuth string
	var gotReq capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, tok := range []string{"选中", "文本后，", "按 ", "SUPER+H ", "整理 42 字。"} {
			writeSSEDelta(w, flusher, tok)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	client := llm.NewClient(srv.URL+"/v1", "test-model", "secret-token", "low", 5*time.Second)
	var updates []string
	res, err := polish.Run(context.Background(), client, "然后呢，选中文本后按 SUPER+H 整理 42 字", config.DefaultConfig().Chunk, func(p polish.Progress) {
		updates = append(updates, p.AccumText)
	})
	if err != nil {
		t.Fatalf("polish.Run failed: %v", err)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if !gotReq.Stream || gotReq.Model != "test-model" || gotReq.ReasoningEffort != "low" {
		t.Fatalf("unexpected request: %+v", gotReq)
	}
	want := "选中文本后，按 SUPER+H 整理 42 字。"
	if res.Polished != want {
		t.Fatalf("got %q, want %q", res.Polished, want)
	}
	if len(updates) < 5 {
		t.Fatalf("expected incremental stream updates, got %d", len(updates))
	}
	if res.Report.HasWarning {
		t.Fatalf("expected no warning, got %+v", res.Report)
	}
}

func TestLongTextChunkingAndSeamContext(t *testing.T) {
	var mu sync.Mutex
	var reqs []capturedRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req capturedRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		idx := len(reqs) + 1
		reqs = append(reqs, req)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		writeSSEDelta(w, flusher, fmt.Sprintf("整理段落%d。本段保留关键编号 2026%d。", idx, idx))
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	var sb strings.Builder
	for i := 1; i <= 5; i++ {
		if i > 1 {
			sb.WriteString("\n\n")
		}
		fmt.Fprintf(&sb, "第%d段开始。", i)
		sb.WriteString(strings.Repeat("这是一个用来测试长文本自然段自动分块与衔接上下文传递的中文句子。", 17))
	}
	longText := sb.String()
	if utf8.RuneCountInString(longText) <= 1500 {
		t.Fatalf("expected long test input > 1500 runes, got %d", utf8.RuneCountInString(longText))
	}

	var maxChunkTotal int
	client := llm.NewClient(srv.URL, "chunk-model", "k", "low", 5*time.Second)
	cfg := config.ChunkConfig{ThresholdChars: 1500, MaxChars: 1000}
	res, err := polish.Run(context.Background(), client, longText, cfg, func(p polish.Progress) {
		if p.ChunkTotal > maxChunkTotal {
			maxChunkTotal = p.ChunkTotal
		}
	})
	if err != nil {
		t.Fatalf("long polish failed: %v", err)
	}
	if maxChunkTotal < 3 {
		t.Fatalf("expected at least 3 chunks, got %d", maxChunkTotal)
	}
	if len(reqs) != maxChunkTotal {
		t.Fatalf("expected %d requests, got %d", maxChunkTotal, len(reqs))
	}
	for i := 1; i < len(reqs); i++ {
		userMsg := reqs[i].Messages[1].Content
		wantTail := fmt.Sprintf("本段保留关键编号 2026%d。", i)
		if !strings.Contains(userMsg, wantTail) {
			t.Fatalf("chunk %d missing previous tail %q in prompt: %q", i+1, wantTail, userMsg)
		}
	}
	for i := 1; i <= maxChunkTotal; i++ {
		wantPart := fmt.Sprintf("整理段落%d。本段保留关键编号 2026%d。", i, i)
		if !strings.Contains(res.Polished, wantPart) {
			t.Fatalf("merged text missing %q: %q", wantPart, res.Polished)
		}
	}
}

func TestFidelityAlertsAndCleanPass(t *testing.T) {
	missingReport := polish.VerifyFidelity(
		"计划在 2026-12-24 交付 3 个模块，预算 1500 元。",
		"计划近期交付模块，预算待确认。",
	)
	if !missingReport.HasWarning {
		t.Fatalf("expected warning for missing numbers")
	}
	if len(missingReport.MissingNumbers) != 3 {
		t.Fatalf("expected 3 missing numbers, got %v", missingReport.MissingNumbers)
	}
	if !missingReport.LengthDropAlert {
		t.Fatalf("expected length drop alert, ratio=%.2f", missingReport.LengthDropRatio)
	}

	dropOnly := polish.VerifyFidelity(
		strings.Repeat("这是一段正常长度且没有任何数字的中文测试文本内容。", 4),
		"这是一段被过度缩减的中文文本。",
	)
	if !dropOnly.LengthDropAlert || !dropOnly.HasWarning {
		t.Fatalf("expected drop alert for >35%% reduction, got %+v", dropOnly)
	}

	clean := polish.VerifyFidelity(
		"嗯，那个 2026 年 12 月 24 日发布 3 个功能，延迟低于 150 毫秒。",
		"2026 年 12 月 24 日发布 3 个功能，延迟低于 150 毫秒。",
	)
	if clean.HasWarning {
		t.Fatalf("expected clean fidelity report, got %+v", clean)
	}
}

func TestLLMErrorHandling(t *testing.T) {
	t.Run("http_500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream failure", http.StatusInternalServerError)
		}))
		defer srv.Close()
		client := llm.NewClient(srv.URL, "m", "k", "", 2*time.Second)
		_, err := client.StreamChat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil)
		if err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("expected HTTP 500 error, got %v", err)
		}
	})

	t.Run("invalid_sse_json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {not-json\n\n")
		}))
		defer srv.Close()
		client := llm.NewClient(srv.URL, "m", "k", "", 2*time.Second)
		_, err := client.StreamChat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil)
		if err == nil || !strings.Contains(err.Error(), "invalid SSE frame") {
			t.Fatalf("expected invalid SSE frame error, got %v", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()
		client := llm.NewClient(srv.URL, "m", "k", "", 120*time.Millisecond)
		_, err := client.StreamChat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil)
		if err == nil {
			t.Fatalf("expected timeout error")
		}
	})
}

func TestIPCTriggerDeduplication(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "hone.sock")
	srv := ipc.NewServer(sock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var started atomic.Int32
	releaseCh := make(chan struct{})
	enteredCh := make(chan struct{}, 1)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(ctx, func(done func()) {
			defer done()
			started.Add(1)
			enteredCh <- struct{}{}
			<-releaseCh
		})
	}()

	var ready bool
	for range 20 {
		resp, err := ipc.Trigger(sock, 200*time.Millisecond)
		if err == nil {
			if resp.Status != "accepted" {
				t.Fatalf("first trigger expected accepted, got %+v", resp)
			}
			ready = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("server failed to accept connection")
	}

	<-enteredCh

	resp2, err := ipc.Trigger(sock, time.Second)
	if err != nil {
		t.Fatalf("second trigger error: %v", err)
	}
	if resp2.Status != "busy" {
		t.Fatalf("expected busy while active, got %+v", resp2)
	}

	close(releaseCh)
	time.Sleep(50 * time.Millisecond)

	resp3, err := ipc.Trigger(sock, time.Second)
	if err != nil {
		t.Fatalf("third trigger error: %v", err)
	}
	if resp3.Status != "accepted" {
		t.Fatalf("expected accepted after release, got %+v", resp3)
	}
	if started.Load() != 1 && started.Load() != 2 {
		t.Fatalf("unexpected trigger count: %d", started.Load())
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("server exited with error: %v", err)
	}
}

func TestMonitorCenteredPositioning(t *testing.T) {
	dp1 := hypr.Monitor{
		ID:        0,
		Name:      "DP-1",
		X:         1350,
		Y:         0,
		Width:     3840,
		Height:    2160,
		Scale:     1.6,
		Transform: 0,
		Reserved:  [4]int{0, 26, 0, 0},
		Focused:   true,
	}
	hdmi := hypr.Monitor{
		ID:        1,
		Name:      "HDMI-A-1",
		X:         0,
		Y:         0,
		Width:     3840,
		Height:    2160,
		Scale:     1.6,
		Transform: 1,
		Reserved:  [4]int{0, 26, 0, 0},
		Focused:   false,
	}
	monitors := []hypr.Monitor{dp1, hdmi}

	lw, lh := dp1.LogicalSize()
	if lw != 2400 || lh != 1350 {
		t.Fatalf("DP-1 logical size got %dx%d, want 2400x1350", lw, lh)
	}
	hw, hh := hdmi.LogicalSize()
	if hw != 1350 || hh != 2400 {
		t.Fatalf("HDMI-A-1 rotated logical size got %dx%d, want 1350x2400", hw, hh)
	}

	mon, ok := hypr.FindMonitorForWindow(hypr.ActiveWindow{Address: "0xabc", Monitor: 1}, monitors)
	if !ok || mon.Name != "HDMI-A-1" {
		t.Fatalf("expected HDMI-A-1 for active window on monitor 1, got %+v", mon)
	}

	monFallback, ok := hypr.FindMonitorForWindow(hypr.ActiveWindow{}, monitors)
	if !ok || monFallback.Name != "DP-1" {
		t.Fatalf("expected focused DP-1 fallback, got %+v", monFallback)
	}

	w, h := hypr.ComputeWindowSize(120, dp1)
	if w != 640 || h != 260 {
		t.Fatalf("short window size got %dx%d, want 640x260", w, h)
	}

	dpX, dpY := hypr.ComputeCenteredPosition(dp1, w, h)
	if dpX != 1350+(2400-w)/2 || dpY != 26+(1324-h)/2 {
		t.Fatalf("DP-1 centered position got (%d,%d), want (%d,%d)", dpX, dpY, 1350+(2400-w)/2, 26+(1324-h)/2)
	}

	hdmiX, hdmiY := hypr.ComputeCenteredPosition(hdmi, w, h)
	if hdmiX != (1350-w)/2 || hdmiY != 26+(2374-h)/2 {
		t.Fatalf("HDMI-A-1 centered position got (%d,%d), want (%d,%d)", hdmiX, hdmiY, (1350-w)/2, 26+(2374-h)/2)
	}

	clients := []hypr.Client{
		{Address: "0x1", Class: hypr.AppID, PID: 100, Mapped: false, At: [2]int{0, 0}, Size: [2]int{w, h}},
		{Address: "0x2", Class: hypr.AppID, PID: 200, Mapped: true, At: [2]int{0, 0}, Size: [2]int{w, h}},
		{Address: "0x3", Class: "other", PID: 100, Mapped: true, At: [2]int{0, 0}, Size: [2]int{w, h}},
		{Address: "0x4", Class: hypr.AppID, PID: 100, Mapped: true, At: [2]int{dpX + 2, dpY - 1}, Size: [2]int{w, h}},
	}
	found, ok := hypr.FindMappedClient(clients, hypr.AppID, 100)
	if !ok || found.Address != "0x4" {
		t.Fatalf("expected mapped client 0x4, got %+v (ok=%v)", found, ok)
	}
	if !hypr.IsWindowAt(found, dpX, dpY, w, h, 4) {
		t.Fatalf("expected client %+v to match (%d,%d %dx%d) within tol 4", found, dpX, dpY, w, h)
	}
	if hypr.IsWindowAt(found, dpX+20, dpY, w, h, 4) {
		t.Fatalf("expected client %+v not to match shifted target", found)
	}

	if !hypr.IsTerminal([]string{"terminal*"}) || hypr.IsTerminal([]string{"floating-window"}) {
		t.Fatalf("IsTerminal tag detection failed")
	}
}

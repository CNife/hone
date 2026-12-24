package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Client struct {
	baseURL         string
	model           string
	apiKey          string
	reasoningEffort string
	httpClient      *http.Client
	timeout         time.Duration
}

type chatRequest struct {
	Model           string    `json:"model"`
	Messages        []Message `json:"messages"`
	Stream          bool      `json:"stream"`
	ReasoningEffort string    `json:"reasoning_effort,omitempty"`
}

type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func NewClient(baseURL, model, apiKey, reasoningEffort string, timeout time.Duration) *Client {
	return &Client{
		baseURL:         strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		model:           strings.TrimSpace(model),
		apiKey:          strings.TrimSpace(apiKey),
		reasoningEffort: strings.TrimSpace(reasoningEffort),
		httpClient:      &http.Client{},
		timeout:         timeout,
	}
}

func (c *Client) StreamChat(ctx context.Context, messages []Message, onDelta func(string)) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	body, err := json.Marshal(chatRequest{
		Model:           c.model,
		Messages:        messages,
		Stream:          true,
		ReasoningEffort: c.reasoningEffort,
	})
	if err != nil {
		return "", fmt.Errorf("encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request llm: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(snippet))
		if msg == "" {
			return "", fmt.Errorf("llm HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("llm HTTP %d: %s", resp.StatusCode, msg)
	}

	reader := bufio.NewReader(resp.Body)
	var out strings.Builder
	frames := 0

	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed != "" && !strings.HasPrefix(trimmed, ":") {
				if strings.HasPrefix(trimmed, "data:") {
					payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
					if payload == "[DONE]" {
						return out.String(), nil
					}
					var chunk sseChunk
					if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
						return "", fmt.Errorf("invalid SSE frame: %w", err)
					}
					if chunk.Error != nil && chunk.Error.Message != "" {
						return "", fmt.Errorf("llm stream error: %s", chunk.Error.Message)
					}
					frames++
					for _, choice := range chunk.Choices {
						if choice.Delta.Content != "" {
							out.WriteString(choice.Delta.Content)
							if onDelta != nil {
								onDelta(choice.Delta.Content)
							}
						}
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if frames == 0 {
					return "", errors.New("empty or non-SSE response from llm")
				}
				return out.String(), nil
			}
			return "", fmt.Errorf("read llm stream: %w", readErr)
		}
	}
}

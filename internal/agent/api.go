package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type apiRunner struct {
	base, model, keyEnv string
	maxTokens           int
	client              *http.Client
}

func (apiRunner) Name() string { return "api" }

const DefaultKeyEnv = "GYM_API_KEY"

func newAPI(c Config, model string) (Runner, error) {
	if c.APIBase == "" {
		return nil, errors.New("agent api needs api_base (e.g. gym config api_base https://openrouter.ai/api/v1)")
	}
	if model == "" {
		return nil, errors.New("agent api needs a model (gym config model NAME)")
	}
	env := c.APIKeyEnv
	if env == "" {
		env = DefaultKeyEnv
	}
	return apiRunner{base: strings.TrimRight(c.APIBase, "/"), model: model, keyEnv: env, maxTokens: c.APIMaxTokens,
		client: &http.Client{Timeout: time.Duration(c.TimeoutSec) * time.Second}}, nil
}

type apiError struct {
	status int
	msg    string
}

func (e apiError) Error() string { return fmt.Sprintf("api [%d]: %s", e.status, e.msg) }

func (r apiRunner) Run(ctx context.Context, prompt string) (string, error) {
	body := map[string]any{
		"model":    r.model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
		"stream":   false,
	}
	if r.maxTokens > 0 {
		body["max_tokens"] = r.maxTokens
	}
	b, _ := json.Marshal(body)
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+"/chat/completions", bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if key := os.Getenv(r.keyEnv); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := r.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			last = fmt.Errorf("api: %w", err)
			if !sleep(ctx, attempt, 0) {
				return "", ctx.Err()
			}
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return parseCompletion(raw)
		}
		e := apiError{resp.StatusCode, errMessage(raw)}
		switch {
		case resp.StatusCode == 401 || resp.StatusCode == 403:
			if os.Getenv(r.keyEnv) == "" {
				e.msg += fmt.Sprintf(" (no key: $%s is empty)", r.keyEnv)
			}
			return "", fmt.Errorf("%w: not authorized", e)
		case resp.StatusCode == 402 || quotaWords(e.msg):
			return "", fmt.Errorf("%w: quota exceeded", e)
		case resp.StatusCode == 429 || resp.StatusCode >= 500:
			last = e
			retry, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if !sleep(ctx, attempt, time.Duration(retry)*time.Second) {
				return "", ctx.Err()
			}
		default:
			return "", e
		}
	}
	return "", last
}

func quotaWords(m string) bool {
	m = strings.ToLower(m)
	return strings.Contains(m, "quota") || strings.Contains(m, "insufficient") || strings.Contains(m, "credit") || strings.Contains(m, "billing")
}

func sleep(ctx context.Context, attempt int, at time.Duration) bool {
	d := time.Duration(1<<attempt) * 2 * time.Second
	if at > 0 && at < 2*time.Minute {
		d = at
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func errMessage(raw []byte) string {
	var e struct {
		Error any    `json:"error"`
		Msg   string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil {
		switch x := e.Error.(type) {
		case map[string]any:
			if m, ok := x["message"].(string); ok {
				return m
			}
		case string:
			return x
		}
		if e.Msg != "" {
			return e.Msg
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func parseCompletion(raw []byte) (string, error) {
	var r struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || len(r.Choices) == 0 {
		return "", fmt.Errorf("api: unexpected reply: %s", errMessage(raw))
	}
	var text string
	switch c := r.Choices[0].Message.Content.(type) {
	case string:
		text = c
	case []any:
		for _, p := range c {
			if m, ok := p.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					text += t
				}
			}
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("api: empty reply")
	}
	if r.Choices[0].FinishReason == "length" {
		return text, errors.New("api: the reply was cut off at the model's output limit (raise api_max_tokens)")
	}
	return text, nil
}

func CheckAPIBase(v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("api_base must be an http(s) URL, e.g. https://openrouter.ai/api/v1 or http://localhost:11434/v1")
	}
	return nil
}

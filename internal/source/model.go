package source

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Part struct {
	T         string `json:"t"`
	Text      string `json:"text,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Input     string `json:"input,omitempty"`
	Output    string `json:"output,omitempty"`
	Error     bool   `json:"error,omitempty"`
}

type Msg struct {
	N          int     `json:"n"`
	TS         float64 `json:"ts"`
	Session    string  `json:"session"`
	Sub        bool    `json:"sub,omitempty"`
	Role       string  `json:"role"`
	Compaction bool    `json:"compaction,omitempty"`
	Summary    bool    `json:"summary,omitempty"`
	Aborted    bool    `json:"aborted,omitempty"`
	Parts      []Part  `json:"parts,omitempty"`
}

type Session struct {
	Agent string `json:"agent"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Dir   string `json:"dir"`
	Path  string `json:"path"`
	Msgs  []Msg  `json:"-"`
	Notes []string
}

func (s *Session) Compactions() int {
	n := 0
	for _, m := range s.Msgs {
		if m.Compaction && !m.Sub {
			n++
		}
	}
	return n
}

type obj = map[string]any

func mget(v any, k string) obj {
	if m, ok := v.(obj); ok {
		if x, ok := m[k].(obj); ok {
			return x
		}
	}
	return obj{}
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return jsonStr(v)
}

func jsonStr(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimRight(b.String(), "\n")
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, b := range x {
			switch bb := b.(type) {
			case string:
				out = append(out, bb)
			case obj:
				if t, ok := bb["text"]; ok {
					out = append(out, text(t))
				} else if ty, _ := bb["type"].(string); ty == "image" || ty == "document" {
					out = append(out, "["+ty+"]")
				} else {
					out = append(out, jsonStr(bb))
				}
			default:
				out = append(out, jsonStr(bb))
			}
		}
		return strings.Join(out, "\n")
	case obj:
		for _, k := range []string{"text", "output", "content", "message"} {
			if s, ok := x[k].(string); ok {
				return s
			}
		}
		return jsonStr(x)
	}
	return jsonStr(v)
}

func toMs(v any) float64 {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int64:
		f = float64(x)
	case int:
		f = float64(x)
	case json.Number:
		f, _ = x.Float64()
	case string:
		if x == "" {
			return 0
		}
		if p, err := strconv.ParseFloat(x, 64); err == nil {
			f = p
		} else if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return float64(t.UnixMilli())
		} else {
			return 0
		}
	default:
		return 0
	}
	if f <= 0 {
		return 0
	}
	if f < 1e11 {
		return f * 1000
	}
	return f
}

func Clip(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf(" …[+%d bytes]", len(s)-cut)
}

func hasPrefixAny(s string, ps ...string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func Short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n*2/3 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "…"
}

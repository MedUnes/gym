package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/medunes/gym/internal/paths"
)

func TestConfigSetValidates(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	fakeBin(t, "opencode", `case "$1" in
models) printf 'opencode/deepseek-v4.1-flash-free\nopencode/big-pickle\nanthropic/claude-sonnet-4-5\n';;
esac`)
	bad := map[[2]string]string{
		{"agent", "chatgpt"}:            "use claude, opencode, api, cmd or manual",
		{"since", "two weeks"}:          "not a window",
		{"passes", "0"}:                 "positive whole number",
		{"colour", "red"}:               "unknown setting",
		{"model", "PROVIDER MODEL"}:     "doesn't look like a model id",
		{"model", "deepseek"}:           "provider/model",
		{"model", "opencode/deepseek"}:  "did you mean: opencode/deepseek-v4.1-flash-free",
		{"model", "opencode/gpt-9-pro"}: "doesn't list",
	}
	if _, err := SetConfig("agent", "opencode"); err != nil {
		t.Fatal(err)
	}
	for kv, want := range bad {
		if _, err := SetConfig(kv[0], kv[1]); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s=%q: want %q, got %v", kv[0], kv[1], want, err)
		}
	}
	for _, kv := range [][2]string{{"model", "opencode/deepseek-v4.1-flash-free"}, {"since", "30d"}, {"passes", "1"}, {"agent", "none"}} {
		if _, err := SetConfig(kv[0], kv[1]); err != nil {
			t.Fatalf("%v: %v", kv, err)
		}
	}
	c := LoadConfig()
	if c.Agent != "manual" || c.Model != "opencode/deepseek-v4.1-flash-free" || c.Since != "30d" || c.Passes != 1 {
		t.Fatalf("loaded %+v", c)
	}
	if _, err := SetConfig("model", "default"); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Model != "" {
		t.Fatalf("default must remove the key: %q", c.Model)
	}
}

func TestConfigOldNamesAndDefaults(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	if c := LoadConfig(); c.Passes != 3 || c.Since != "14d" || c.ChunkBytes != 90000 {
		t.Fatalf("defaults %+v", c)
	}
	os.MkdirAll(paths.Gym(), 0o700)
	os.WriteFile(paths.Config(), []byte(`{"agent":"none","merge_samples":2}`), 0o600)
	if c := LoadConfig(); c.Passes != 2 || c.Agent != "manual" {
		t.Fatalf("old names %+v", c)
	}
	lines, err := ConfigLines()
	if err != nil || !strings.Contains(strings.Join(lines, "\n"), "config (as merge_samples)") {
		t.Fatalf("lines %v %v", err, lines)
	}
	if _, err := SetConfig("passes", "4"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(paths.Config())
	if strings.Contains(string(b), "merge_samples") || !strings.Contains(string(b), `"passes": 4`) {
		t.Fatalf("old key must be replaced: %s", b)
	}
	if st, _ := os.Stat(paths.Config()); st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v", st.Mode())
	}
}

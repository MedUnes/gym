package paths

import (
	"os"
	"path/filepath"
	"strings"
)

func home() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return "."
	}
	return h
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return Expand(v)
	}
	return def
}

func Expand(p string) string {
	if p == "~" {
		return home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home(), p[2:])
	}
	return p
}

func Gym() string { return env("GYM_HOME", filepath.Join(home(), "gym")) }

func Scans() string { return filepath.Join(Gym(), "scans") }

func Work() string { return filepath.Join(Gym(), "work") }

func Gyms() string { return filepath.Join(Gym(), "gyms") }

func Profile() string { return filepath.Join(Gym(), "profile.json") }

func Queue() string { return filepath.Join(Gym(), "queue.json") }

func Config() string { return filepath.Join(Gym(), "config.json") }

func ClaudeHome() string { return env("CLAUDE_CONFIG_DIR", filepath.Join(home(), ".claude")) }

func ClaudeProjects() string { return filepath.Join(ClaudeHome(), "projects") }

func OpencodeData() string {
	if v := os.Getenv("OPENCODE_DATA"); v != "" {
		return Expand(v)
	}
	return filepath.Join(env("XDG_DATA_HOME", filepath.Join(home(), ".local", "share")), "opencode")
}

func OpencodeDB() string { return env("GYM_OPENCODE_DB", filepath.Join(OpencodeData(), "opencode.db")) }

func OpencodeConfig() string {
	return filepath.Join(env("XDG_CONFIG_HOME", filepath.Join(home(), ".config")), "opencode")
}

func MkPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

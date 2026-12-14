package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for tg-ops-commander.
type Config struct {
	BotToken          string
	APIBaseURL        string
	AllowedUserIDs    map[int64]struct{}
	AllowedContainers map[string]struct{}
	AllowedServices   []string
	WatchDiskPath     string
	AlertLoadThresh   float64
	AlertMemPercent   float64
	AlertDiskPercent  float64
	AlertInterval     time.Duration
	AlertCooldown     time.Duration
	PollTimeoutSec    int
	CmdTimeout        time.Duration
}

// Load reads settings from optional .env files and environment variables.
func Load(envFiles ...string) (Config, error) {
	for _, p := range envFiles {
		_ = loadDotEnvIfExists(p)
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		_ = loadDotEnvIfExists(filepath.Join(home, ".tg-ops-commander.env"))
	}

	cfg := Config{
		BotToken:          strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		APIBaseURL:        strings.TrimSpace(envOrDefault("TELEGRAM_API_BASE_URL", "https://api.telegram.org")),
		AllowedUserIDs:    parseInt64Set(os.Getenv("TELEGRAM_ALLOWED_USER_IDS")),
		AllowedContainers: parseStringSet(os.Getenv("ALLOWED_CONTAINERS")),
		AllowedServices:   parseStringSlice(os.Getenv("ALLOWED_SERVICES")),
		WatchDiskPath:     envOrDefault("WATCH_DISK_PATH", "/"),
		AlertLoadThresh:   parseFloatOrDefault(os.Getenv("ALERT_LOAD_THRESHOLD"), 6.0),
		AlertMemPercent:   parseFloatOrDefault(os.Getenv("ALERT_MEM_PERCENT"), 90.0),
		AlertDiskPercent:  parseFloatOrDefault(os.Getenv("ALERT_DISK_PERCENT"), 88.0),
		AlertInterval:     parseDurationOrDefault(os.Getenv("ALERT_INTERVAL"), 60*time.Second),
		AlertCooldown:     parseDurationOrDefault(os.Getenv("ALERT_COOLDOWN"), 15*time.Minute),
		PollTimeoutSec:    parseIntOrDefault(os.Getenv("POLL_TIMEOUT_SEC"), 25),
		CmdTimeout:        parseDurationOrDefault(os.Getenv("CMD_TIMEOUT"), 8*time.Second),
	}

	return cfg, nil
}

// ValidateBot ensures the bot cannot start without a token or RBAC allowlist.
func (c Config) ValidateBot() error {
	if strings.TrimSpace(c.BotToken) == "" {
		return errors.New("TELEGRAM_BOT_TOKEN is required")
	}
	if len(c.AllowedUserIDs) == 0 {
		return errors.New("TELEGRAM_ALLOWED_USER_IDS must contain at least one numeric Telegram user ID (zero-trust RBAC guard)")
	}
	return nil
}

// OrderedAllowedIDs returns deterministic slice of admin user IDs for startup alerts.
func (c Config) OrderedAllowedIDs() []int64 {
	out := make([]int64, 0, len(c.AllowedUserIDs))
	for id := range c.AllowedUserIDs {
		out = append(out, id)
	}
	// Simple insertion sort keeps zero external imports.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func loadDotEnvIfExists(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		val = strings.Trim(val, `"'`)
		if os.Getenv(key) == "" && val != "" {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func parseInt64Set(raw string) map[int64]struct{} {
	set := make(map[int64]struct{})
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil && id != 0 {
			set[id] = struct{}{}
		}
	}
	return set
}

func parseStringSet(raw string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, s := range parseStringSlice(raw) {
		set[s] = struct{}{}
	}
	return set
}

func parseStringSlice(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseFloatOrDefault(raw string, def float64) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return def
	}
	return v
}

func parseIntOrDefault(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func parseDurationOrDefault(raw string, def time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return def
	}
	return d
}

// RedactToken masks all but the bot ID prefix for safe logging.
func RedactToken(tok string) string {
	parts := strings.SplitN(tok, ":", 2)
	if len(parts) != 2 || len(parts[1]) < 6 {
		return "<unset>"
	}
	return fmt.Sprintf("%s:***redacted***", parts[0])
}

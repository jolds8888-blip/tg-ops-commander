package bot

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jolds8888-blip/tg-ops-commander/internal/config"
	"github.com/jolds8888-blip/tg-ops-commander/internal/docker"
	"github.com/jolds8888-blip/tg-ops-commander/internal/sysinfo"
)

type fakeRunner struct {
	calls []string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if len(args) >= 1 && args[0] == "ps" {
		return []byte(`{"ID":"111","Names":"n8n-relay","Image":"n8n-relay:1.0","State":"running","Status":"Up 2h"}`), nil
	}
	if len(args) >= 1 && args[0] == "is-active" {
		return []byte("active\n"), nil
	}
	return []byte("ok\n"), nil
}

type sentRecord struct {
	Method  string
	Payload map[string]any
}

func TestCommanderRBACAndInteractiveCallbacksAndAlerts(t *testing.T) {
	var mu sync.Mutex
	var sent []sentRecord

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]

		mu.Lock()
		sent = append(sent, sentRecord{Method: method, Payload: payload})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()

	cfg := config.Config{
		BotToken:   "123456:TEST_TOKEN_ABC",
		APIBaseURL: srv.URL,
		AllowedUserIDs: map[int64]struct{}{
			777001: {},
		},
		AllowedContainers: map[string]struct{}{
			"n8n-relay": {},
		},
		AllowedServices:  []string{"docker"},
		WatchDiskPath:    "/",
		AlertLoadThresh:  4.0,
		AlertMemPercent:  85.0,
		AlertDiskPercent: 90.0,
		AlertCooldown:    10 * time.Minute,
		CmdTimeout:       2 * time.Second,
	}

	runner := &fakeRunner{}
	insp := docker.NewInspector(runner, cfg.AllowedContainers)
	client := NewClient(srv.URL, cfg.BotToken)
	cmd := NewCommander(cfg, client, insp, log.New(io.Discard, "", 0))

	cmd.Collect = func(_ string) (sysinfo.Snapshot, error) {
		return sysinfo.Snapshot{
			Hostname:  "prod-edge-01",
			OS:        "linux",
			Arch:      "amd64",
			CPUCores:  8,
			UptimeStr: "5d 02h 10m",
			Load:      sysinfo.LoadStats{Load1: 5.20, Load5: 3.10, Load15: 2.00},
			Memory:    sysinfo.MemStats{TotalMiB: 16384, UsedMiB: 14745, UsedPercent: 90.0},
			Disk:      sysinfo.DiskStats{Path: "/", TotalGiB: 100.0, UsedGiB: 45.0, FreeGiB: 55.0, UsedPercent: 45.0},
			Timestamp: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
		}, nil
	}

	ctx := context.Background()

	// 1. Unauthorized user message must be silently blocked and counted.
	cmd.HandleUpdate(ctx, Update{
		UpdateID: 1,
		Message: &Message{
			MessageID: 10,
			From:      &User{ID: 999999, Username: "intruder"},
			Chat:      Chat{ID: 999999},
			Text:      "/status",
		},
	})
	if cmd.BlockedCount() != 1 {
		t.Fatalf("expected BlockedCount=1, got %d", cmd.BlockedCount())
	}

	mu.Lock()
	if len(sent) != 0 {
		mu.Unlock()
		t.Fatalf("expected zero Telegram API calls for unauthorized user, got %d", len(sent))
	}
	mu.Unlock()

	// 2. Authorized admin executes /status and receives telemetry card.
	cmd.HandleUpdate(ctx, Update{
		UpdateID: 2,
		Message: &Message{
			MessageID: 11,
			From:      &User{ID: 777001, Username: "john_ops"},
			Chat:      Chat{ID: 777001},
			Text:      "/status",
		},
	})

	// 3. Authorized admin confirms restart via inline callback.
	cmd.HandleUpdate(ctx, Update{
		UpdateID: 3,
		CallbackQuery: &CallbackQuery{
			ID:   "cb-1",
			From: User{ID: 777001, Username: "john_ops"},
			Message: &Message{
				MessageID: 12,
				Chat:      Chat{ID: 777001},
			},
			Data: "confirm_restart:n8n-relay",
		},
	})

	// 4. Alert watchdog fires on first pass and respects cooldown on second pass.
	t0 := time.Now()
	alerts1 := cmd.CheckAlerts(ctx, t0)
	if len(alerts1) != 2 { // load + mem exceeded, disk OK
		t.Fatalf("expected 2 triggered alerts, got %d: %v", len(alerts1), alerts1)
	}
	alerts2 := cmd.CheckAlerts(ctx, t0.Add(2*time.Minute))
	if len(alerts2) != 0 {
		t.Fatalf("expected cooldown to suppress repeat alerts, got %v", alerts2)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sent) < 4 {
		t.Fatalf("expected >=4 Telegram API requests, got %d", len(sent))
	}

	statusText, _ := sent[0].Payload["text"].(string)
	if !strings.Contains(statusText, "prod-edge-01") || !strings.Contains(statusText, "90.0%") {
		t.Fatalf("unexpected /status card text: %q", statusText)
	}

	foundRestart := false
	for _, call := range runner.calls {
		if call == "docker restart n8n-relay" {
			foundRestart = true
		}
	}
	if !foundRestart {
		t.Fatalf("expected docker restart call via callback, got %v", runner.calls)
	}
}

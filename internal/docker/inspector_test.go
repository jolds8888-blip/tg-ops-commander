package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type mockRunner struct {
	calls []string
	out   []byte
	err   error
}

func (m *mockRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	m.calls = append(m.calls, name+" "+strings.Join(args, " "))
	return m.out, m.err
}

func TestListContainersAndAllowlistedRestart(t *testing.T) {
	ndjson := `{"ID":"abc123","Names":"n8n-relay","Image":"ghcr.io/jolds8888-blip/n8n-relay:latest","State":"running","Status":"Up 4 hours"}
{"ID":"def456","Names":"postgres-db","Image":"postgres:16-alpine","State":"running","Status":"Up 4 hours"}`

	runner := &mockRunner{out: []byte(ndjson)}
	insp := NewInspector(runner, map[string]struct{}{
		"n8n-relay": {},
	})

	list, err := insp.ListContainers(context.Background())
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}
	if len(list) != 2 || list[0].Names != "n8n-relay" || list[1].Names != "postgres-db" {
		t.Fatalf("unexpected container list: %+v", list)
	}

	// Non-allowlisted container must be blocked.
	if err := insp.RestartContainer(context.Background(), "postgres-db"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("expected ErrNotAllowed for postgres-db, got %v", err)
	}

	// Shell injection / invalid characters must be rejected.
	if err := insp.RestartContainer(context.Background(), "n8n-relay;rm -rf /"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}

	// Allowlisted container should run docker restart cleanly.
	if err := insp.RestartContainer(context.Background(), "n8n-relay"); err != nil {
		t.Fatalf("expected allowlisted restart to succeed, got %v", err)
	}

	lastCall := runner.calls[len(runner.calls)-1]
	if lastCall != "docker restart n8n-relay" {
		t.Fatalf("unexpected docker command: %q", lastCall)
	}
}

func TestTailLogsValidation(t *testing.T) {
	runner := &mockRunner{out: []byte("2026-12-14 relay ok\n")}
	insp := NewInspector(runner, nil)

	if _, err := insp.TailLogs(context.Background(), "../etc/passwd", 10); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}

	logs, err := insp.TailLogs(context.Background(), "n8n-relay", 500)
	if err != nil {
		t.Fatalf("TailLogs failed: %v", err)
	}
	if logs != "2026-12-14 relay ok" {
		t.Fatalf("unexpected logs output: %q", logs)
	}
	if runner.calls[0] != "docker logs --tail 80 n8n-relay" {
		t.Fatalf("expected clamped tail lines 80, got %q", runner.calls[0])
	}
}

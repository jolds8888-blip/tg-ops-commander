package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var (
	// ErrInvalidName rejects malformed container/service names before exec.
	ErrInvalidName = errors.New("invalid container or service name")
	// ErrNotAllowed prevents unauthorized restarts when allowlist is enforced.
	ErrNotAllowed = errors.New("container is not in ALLOWED_CONTAINERS allowlist")

	validNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]{0,127}$`)
)

// Runner abstracts external command execution so tests can mock Docker & systemd cleanly.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner executes OS binaries directly without invoking a shell.
type ExecRunner struct{}

// Run executes the target binary directly with context cancellation.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	err := cmd.Run()
	return combined.Bytes(), err
}

// Container describes a Docker container summary parsed from `docker ps -a --format '{{json .}}'`.
type Container struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Status string `json:"Status"`
}

// ServiceStatus describes systemd unit health.
type ServiceStatus struct {
	Name   string `json:"name"`
	Active string `json:"active"`
}

// Inspector wraps safe Docker and systemd queries.
type Inspector struct {
	Runner            Runner
	AllowedContainers map[string]struct{}
}

// NewInspector initializes an Inspector with ExecRunner fallback.
func NewInspector(runner Runner, allowedContainers map[string]struct{}) *Inspector {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Inspector{
		Runner:            runner,
		AllowedContainers: allowedContainers,
	}
}

// ListContainers returns Docker containers without failing the entire app if Docker is absent.
func (in *Inspector) ListContainers(ctx context.Context) ([]Container, error) {
	out, err := in.Runner.Run(ctx, "docker", "ps", "-a", "--format", "{{json .}}")
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("docker ps failed: %s", msg)
	}

	var list []Container
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var c Container
		if err := json.Unmarshal([]byte(line), &c); err == nil {
			list = append(list, c)
		}
	}
	return list, scanner.Err()
}

// TailLogs returns the last N lines of logs for a valid container name.
func (in *Inspector) TailLogs(ctx context.Context, container string, lines int) (string, error) {
	if !validNameRe.MatchString(container) {
		return "", ErrInvalidName
	}
	if lines <= 0 {
		lines = 25
	}
	if lines > 80 {
		lines = 80
	}
	out, err := in.Runner.Run(ctx, "docker", "logs", "--tail", strconv.Itoa(lines), container)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("docker logs %s: %s", container, msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// CanRestart reports whether container is explicitly allowed to be restarted.
func (in *Inspector) CanRestart(container string) bool {
	if !validNameRe.MatchString(container) {
		return false
	}
	_, ok := in.AllowedContainers[container]
	return ok
}

// RestartContainer restarts a container only if present in AllowedContainers.
func (in *Inspector) RestartContainer(ctx context.Context, container string) error {
	if !validNameRe.MatchString(container) {
		return ErrInvalidName
	}
	if !in.CanRestart(container) {
		return fmt.Errorf("%w: %s", ErrNotAllowed, container)
	}
	out, err := in.Runner.Run(ctx, "docker", "restart", container)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("docker restart %s: %s", container, msg)
	}
	return nil
}

// CheckServices checks systemd unit states safely using `systemctl is-active`.
func (in *Inspector) CheckServices(ctx context.Context, services []string) []ServiceStatus {
	res := make([]ServiceStatus, 0, len(services))
	for _, svc := range services {
		svc = strings.TrimSpace(svc)
		if !validNameRe.MatchString(svc) {
			res = append(res, ServiceStatus{Name: svc, Active: "invalid-name"})
			continue
		}
		out, err := in.Runner.Run(ctx, "systemctl", "is-active", svc)
		state := strings.TrimSpace(string(out))
		if state == "" && err != nil {
			state = "unavailable"
		}
		res = append(res, ServiceStatus{Name: svc, Active: state})
	}
	return res
}

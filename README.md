<div align="center">

<p align="center">
  <img src="assets/hero-banner.png" alt="tg-ops-commander Hero Banner" width="100%" />
</p>

<h1>🛡️ tg-ops-commander</h1>

<p>
  <strong>Zero-Dependency Go 1.21 Server &amp; Docker Control Bot over Telegram with Strict User-ID RBAC, Linux Telemetry &amp; Watchdog Alerts</strong>
</p>

<p>
  <a href="#-architecture"><img src="https://img.shields.io/badge/Architecture-Pure_Go_Stdlib-0f172a?style=for-the-badge" alt="Architecture"></a>
  <a href="#-60-second-quickstart"><img src="https://img.shields.io/badge/Quickstart-Binary_%7C_Docker-06b6d4?style=for-the-badge" alt="Quickstart"></a>
  <a href="https://github.com/jolds8888-blip/tg-ops-commander/actions"><img src="https://img.shields.io/badge/CI-Go_Race_Tests-10b981?style=for-the-badge&logo=githubactions&logoColor=white" alt="CI Status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-f59e0b?style=for-the-badge" alt="MIT License"></a>
</p>

<p>
  <a href="https://t.me/dmitry_vac"><img src="https://img.shields.io/badge/Telegram-10b981?style=flat-square&logo=telegram&logoColor=white" alt="Telegram"></a>
  <img src="https://img.shields.io/badge/Go-1.21+-0284c7?style=flat-square&logo=go&logoColor=white" alt="Go 1.21">
  <img src="https://img.shields.io/badge/Security-Zero_Trust_RBAC-0d9488?style=flat-square" alt="Zero Trust RBAC">
</p>

</div>

---

## 🎯 Why tg-ops-commander?

Managing VPS nodes, self-hosted `n8n` stacks, and trading/API containers over SSH from a phone is slow and risky when something spikes at 03:00 AM. Heavy monitoring suites (Prometheus + Grafana + exporters) consume hundreds of MB of RAM just to check CPU load or restart one stuck container.

**`tg-ops-commander`** solves this in a **~5 MB static Go binary** with **zero external dependencies**:

1. **Zero-Trust User-ID RBAC Gate:** Refuses to boot unless `TELEGRAM_ALLOWED_USER_IDS` is explicitly configured. Unauthorized messages and callback clicks are dropped and logged (`RBAC_BLOCKED`).
2. **Double-Guarded Container Restarts:** Even authorized admins can only restart containers listed in `ALLOWED_CONTAINERS`, protected by regex container-name validation (`^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$`), zero shell invocation (`exec.CommandContext`), and a 2-step Inline confirmation button.
3. **Native Linux `/proc` Telemetry + Watchdog:** Reads `/proc/loadavg`, `/proc/meminfo`, `/proc/uptime`, and `syscall.Statfs` directly, notifying admins on threshold breaches with anti-spam `ALERT_COOLDOWN`.

---

## 🖥️ Live Control UI &amp; RBAC Code Preview

<table>
  <tr>
    <td width="50%" align="center">
      <strong>Interactive Telegram Cards &amp; Watchdog Logs</strong><br/><br/>
      <img src="assets/tg-ops-preview.png" alt="Telegram Ops Control Preview" width="100%"/><br/><br/>
      <sub>Inline keyboards for 1-tap Docker logs, 2-step allowlisted restarts, and real-time RBAC audit events.</sub>
    </td>
    <td width="50%" align="center">
      <strong>Zero-Trust RBAC &amp; Allowlist Enforcement</strong><br/><br/>
      <img src="assets/code-card-preview.png" alt="Go RBAC Code Preview" width="100%"/><br/><br/>
      <sub>Pure Go 1.21 stdlib verified under <code>go test -v -race ./...</code> using an <code>httptest.NewServer</code> Telegram mock.</sub>
    </td>
  </tr>
</table>

---

## 🏗️ Architecture

```mermaid
flowchart LR
    A["📱 Telegram Admin\nCommands & Inline Buttons"] -->|"Long-Poll / Callbacks"| B["🛡️ RBAC Gate\nTELEGRAM_ALLOWED_USER_IDS"]
    B -->|"Unauthorized ID"| C["🚫 Silent Drop\nAudit Counter + Log"]
    B -->|"Authorized Admin"| D["⚡ Ops Router\n/status /docker /logs /disk"]
    D -->|"Zero-Shell Exec"| E["🐳 Docker & Systemd\nALLOWED_CONTAINERS"]
    F["⏱️ Background Watchdog\nLoad / RAM / Disk"] -->|"Threshold + Cooldown"| A
```

---

## ⚡ 60-Second Quickstart

### Option A: Native Go Binary (Recommended on Linux Hosts)
```bash
git clone git@github.com:jolds8888-blip/tg-ops-commander.git
cd tg-ops-commander
cp .env.example .env
# Set TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_USER_IDS in .env

go test -v -race ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/tg-ops-commander ./cmd/tg-ops

# Quick JSON telemetry check without starting the bot:
./bin/tg-ops-commander --status-json

# Start Telegram Bot + Watchdog daemon:
./bin/tg-ops-commander --env .env
```

### Option B: Docker Container
```bash
docker build -t tg-ops-commander .
docker run -d --name tg-ops \
  --env-file .env \
  -v /var/run/docker.sock:/var/run/docker.sock:ro \
  tg-ops-commander
```

> Note: Grant Docker socket access carefully based on whether you enable `ALLOWED_CONTAINERS` restarts or keep the bot read-only.

---

## 📋 Bot Commands &amp; Environment Reference

| Command / Var | Type | Purpose |
| :--- | :--- | :--- |
| `/start`, `/status` | Bot Command | Live CPU load, RAM/Disk bars, uptime, Docker summary &amp; menu buttons |
| `/docker` | Bot Command | List containers (`[UP]` / `[DOWN]`) with per-container `Logs` &amp; `Restart` buttons |
| `/logs <name> [n]` | Bot Command | Tail last `n` lines (clamped `5..80`) cleanly formatted in `<pre>` |
| `/disk` | Bot Command | Filesystem usage report on `WATCH_DISK_PATH` |
| `/services` | Bot Command | Check `systemctl is-active` for units in `ALLOWED_SERVICES` |
| `TELEGRAM_ALLOWED_USER_IDS` | Required Env | Comma-separated numeric Telegram User IDs allowed to run commands |
| `ALLOWED_CONTAINERS` | Optional Env | Explicit allowlist of container names permitted for `/restart` |
| `ALERT_LOAD_THRESHOLD` / `ALERT_MEM_PERCENT` | Optional Env | Thresholds for background watchdog Telegram push alerts (`ALERT_COOLDOWN`) |

---

## 🔗 Ecosystem Suite

- [**`agy-mission-control`**](https://github.com/jolds8888-blip/agy-mission-control) - Go + TypeScript IDE control plane with Antigravity task board and Telegram alerts
- [**`n8n-go-webhook-relay`**](https://github.com/jolds8888-blip/n8n-go-webhook-relay) - Pure Go HMAC ingress shield, TTL dedupe, backoff retries &amp; replayable DLQ for `n8n`
- [**`n8n-ai-ops-pack`**](https://github.com/jolds8888-blip/n8n-ai-ops-pack) - Secret-free n8n AI ops workflows paired with graph validator &amp; HMAC CLI
- [**`quant-crypto-bot-architecture`**](https://github.com/jolds8888-blip/quant-crypto-bot-architecture) - Polyglot Rust L2 orderbook + Go execution gateway + Python/PyTorch quant architecture
- [**`ast-context-slicer`**](https://github.com/jolds8888-blip/ast-context-slicer) - Zero-dependency Python AST MCP server cutting LLM token usage by 89.3%
- [**`agy-sentinel-plugin`**](https://github.com/jolds8888-blip/agy-sentinel-plugin) - Antigravity lifecycle hooks, log compression, Two-Strike Pivot &amp; `agy_doctor` diagnostics
- [**`hybrid-vfx-skills-v2`**](https://github.com/jolds8888-blip/hybrid-vfx-skills-v2) - Git Release Reel generator, Canvas ARAP Pin Picker &amp; beat-synced CPU VFX

---

## 🤝 Custom Engineering

Need a custom **Go operational bot, zero-dependency telemetry daemon, high-throughput ingress service, or bespoke Telegram/n8n automation** built for your infrastructure?

<p>
  <a href="https://t.me/dmitry_vac"><img src="https://img.shields.io/badge/Telegram-10b981?style=for-the-badge&logo=telegram&logoColor=white" alt="Telegram"></a>
</p>

Built with precision by **John** ([`@jolds8888-blip`](https://github.com/jolds8888-blip)) - MIT License

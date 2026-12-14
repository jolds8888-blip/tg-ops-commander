package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jolds8888-blip/tg-ops-commander/internal/config"
	"github.com/jolds8888-blip/tg-ops-commander/internal/docker"
	"github.com/jolds8888-blip/tg-ops-commander/internal/sysinfo"
)

// Update models the subset of Telegram Bot API Update fields needed for ops commands.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// Message represents an incoming Telegram chat message.
type Message struct {
	MessageID int64  `json:"message_id"`
	From      *User  `json:"from,omitempty"`
	Chat      Chat   `json:"chat"`
	Text      string `json:"text"`
}

// CallbackQuery represents an InlineKeyboard button press.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data"`
}

// User holds Telegram user identity for RBAC verification.
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
}

// Chat identifies the destination Telegram chat.
type Chat struct {
	ID int64 `json:"id"`
}

// InlineKeyboardMarkup defines Telegram inline button rows.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// InlineKeyboardButton represents a single interactive button.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
}

// Client wraps Telegram Bot HTTP API calls.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient creates an API client with bounded HTTP timeouts.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP: &http.Client{
			Timeout: 35 * time.Second,
		},
	}
}

func (c *Client) endpoint(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.BaseURL, c.Token, method)
}

// GetUpdates performs long-polling against Telegram getUpdates.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}
	raw, err := c.postJSON(ctx, "getUpdates", payload)
	if err != nil {
		return nil, err
	}
	var updates []Update
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends an HTML-formatted message with optional inline keyboard.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, kb *InlineKeyboardMarkup) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "HTML",
	}
	if kb != nil {
		payload["reply_markup"] = kb
	}
	_, err := c.postJSON(ctx, "sendMessage", payload)
	return err
}

// EditMessage updates an existing dashboard card in place for smooth UX.
func (c *Client) EditMessage(ctx context.Context, chatID, messageID int64, text string, kb *InlineKeyboardMarkup) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
		"parse_mode": "HTML",
	}
	if kb != nil {
		payload["reply_markup"] = kb
	}
	_, err := c.postJSON(ctx, "editMessageText", payload)
	return err
}

// AnswerCallback closes the Telegram spinner on inline button presses.
func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string) error {
	payload := map[string]any{
		"callback_query_id": callbackID,
	}
	if text != "" {
		payload["text"] = text
	}
	_, err := c.postJSON(ctx, "answerCallbackQuery", payload)
	return err
}

func (c *Client) postJSON(ctx context.Context, method string, body any) (json.RawMessage, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(method), bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var parsed apiResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%s HTTP %d: %s", method, resp.StatusCode, string(respBytes))
	}
	if !parsed.OK {
		return nil, fmt.Errorf("%s failed: %s", method, parsed.Description)
	}
	return parsed.Result, nil
}

// CollectFunc enables deterministic unit testing of Commander metrics.
type CollectFunc func(diskPath string) (sysinfo.Snapshot, error)

// Commander orchestrates RBAC verification, commands, inline actions, and alert watchdogs.
type Commander struct {
	Cfg       config.Config
	TG        *Client
	Inspector *docker.Inspector
	Collect   CollectFunc
	Logger    *log.Logger

	mu         sync.Mutex
	lastAlerts map[string]time.Time
	blocked    uint64
}

// NewCommander wires the Telegram Bot API client, system collector, and Docker inspector.
func NewCommander(cfg config.Config, client *Client, inspector *docker.Inspector, logger *log.Logger) *Commander {
	if logger == nil {
		logger = log.Default()
	}
	return &Commander{
		Cfg:        cfg,
		TG:         client,
		Inspector:  inspector,
		Collect:    sysinfo.Collect,
		Logger:     logger,
		lastAlerts: make(map[string]time.Time),
	}
}

// IsAuthorized validates whether a numeric Telegram user ID exists in the RBAC allowlist.
func (cmd *Commander) IsAuthorized(userID int64) bool {
	if userID == 0 {
		return false
	}
	_, ok := cmd.Cfg.AllowedUserIDs[userID]
	return ok
}

// BlockedCount returns how many unauthorized updates have been rejected.
func (cmd *Commander) BlockedCount() uint64 {
	cmd.mu.Lock()
	defer cmd.mu.Unlock()
	return cmd.blocked
}

// Run starts long-polling and optional watchdog alert monitoring until ctx is cancelled.
func (cmd *Commander) Run(ctx context.Context) error {
	var wg sync.WaitGroup

	if cmd.Cfg.AlertInterval > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd.runWatchdog(ctx)
		}()
	}

	var offset int64
	for {
		if ctx.Err() != nil {
			wg.Wait()
			return nil
		}
		updates, err := cmd.TG.GetUpdates(ctx, offset, cmd.Cfg.PollTimeoutSec)
		if err != nil {
			if ctx.Err() != nil {
				wg.Wait()
				return nil
			}
			cmd.Logger.Printf("poll error: %v", err)
			select {
			case <-ctx.Done():
				wg.Wait()
				return nil
			case <-time.After(3 * time.Second):
			}
			continue
		}

		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			cmd.HandleUpdate(ctx, u)
		}
	}
}

// HandleUpdate routes a single Telegram Message or CallbackQuery after RBAC enforcement.
func (cmd *Commander) HandleUpdate(ctx context.Context, u Update) {
	if u.CallbackQuery != nil {
		cmd.handleCallback(ctx, u.CallbackQuery)
		return
	}
	if u.Message == nil || u.Message.From == nil {
		return
	}
	userID := u.Message.From.ID
	if !cmd.IsAuthorized(userID) {
		cmd.recordBlocked("message", userID, u.Message.From.Username)
		return
	}

	text := strings.TrimSpace(u.Message.Text)
	if text == "" {
		return
	}
	cmd.dispatchCommand(ctx, u.Message.Chat.ID, 0, text, false)
}

func (cmd *Commander) handleCallback(ctx context.Context, cb *CallbackQuery) {
	if !cmd.IsAuthorized(cb.From.ID) {
		cmd.recordBlocked("callback", cb.From.ID, cb.From.Username)
		_ = cmd.TG.AnswerCallback(ctx, cb.ID, "Unauthorized")
		return
	}
	_ = cmd.TG.AnswerCallback(ctx, cb.ID, "")
	if cb.Message == nil {
		return
	}

	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID
	data := strings.TrimSpace(cb.Data)

	switch {
	case strings.HasPrefix(data, "cmd:"):
		sub := "/" + strings.TrimPrefix(data, "cmd:")
		cmd.dispatchCommand(ctx, chatID, msgID, sub, true)
	case strings.HasPrefix(data, "logs:"):
		target := strings.TrimPrefix(data, "logs:")
		text, kb := cmd.renderLogs(ctx, target, 30)
		_ = cmd.TG.SendMessage(ctx, chatID, text, kb)
	case strings.HasPrefix(data, "ask_restart:"):
		target := strings.TrimPrefix(data, "ask_restart:")
		text, kb := cmd.renderRestartPrompt(target)
		_ = cmd.TG.EditMessage(ctx, chatID, msgID, text, kb)
	case strings.HasPrefix(data, "confirm_restart:"):
		target := strings.TrimPrefix(data, "confirm_restart:")
		text, kb := cmd.executeRestart(ctx, target)
		_ = cmd.TG.EditMessage(ctx, chatID, msgID, text, kb)
	}
}

func (cmd *Commander) dispatchCommand(ctx context.Context, chatID, msgID int64, rawText string, edit bool) {
	fields := strings.Fields(rawText)
	if len(fields) == 0 {
		return
	}
	command := strings.ToLower(fields[0])
	if at := strings.IndexByte(command, '@'); at > 0 {
		command = command[:at]
	}

	var outText string
	var kb *InlineKeyboardMarkup

	switch command {
	case "/start", "/help", "/status":
		outText, kb = cmd.renderStatus(ctx)
	case "/docker", "/ps":
		outText, kb = cmd.renderDocker(ctx)
	case "/disk":
		outText, kb = cmd.renderDisk()
	case "/services":
		outText, kb = cmd.renderServices(ctx)
	case "/logs":
		if len(fields) < 2 {
			outText = "Usage: <code>/logs &lt;container_name&gt; [lines]</code>"
			kb = mainMenuKeyboard()
		} else {
			lines := 30
			if len(fields) >= 3 {
				if n, err := strconv.Atoi(fields[2]); err == nil {
					lines = n
				}
			}
			outText, kb = cmd.renderLogs(ctx, fields[1], lines)
		}
	case "/restart":
		if len(fields) < 2 {
			outText = "Usage: <code>/restart &lt;allowed_container&gt;</code>"
			kb = mainMenuKeyboard()
		} else {
			outText, kb = cmd.renderRestartPrompt(fields[1])
		}
	default:
		outText = fmt.Sprintf("Unknown command: <code>%s</code>\nUse the menu below.", html.EscapeString(command))
		kb = mainMenuKeyboard()
	}

	if edit && msgID > 0 {
		if err := cmd.TG.EditMessage(ctx, chatID, msgID, outText, kb); err == nil {
			return
		}
	}
	if err := cmd.TG.SendMessage(ctx, chatID, outText, kb); err != nil {
		cmd.Logger.Printf("sendMessage error: %v", err)
	}
}

func (cmd *Commander) recordBlocked(kind string, userID int64, username string) {
	cmd.mu.Lock()
	cmd.blocked++
	cmd.mu.Unlock()
	cmd.Logger.Printf("RBAC_BLOCKED kind=%s user_id=%d username=%q", kind, userID, username)
}

func (cmd *Commander) renderStatus(ctx context.Context) (string, *InlineKeyboardMarkup) {
	snap, err := cmd.Collect(cmd.Cfg.WatchDiskPath)
	if err != nil {
		return fmt.Sprintf("<b>Host Telemetry Error</b>\n<code>%s</code>", html.EscapeString(err.Error())), mainMenuKeyboard()
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("<b>TG-OPS COMMANDER - %s</b>\n", html.EscapeString(snap.Hostname)))
	b.WriteString(fmt.Sprintf("<code>%s/%s (%d vCPU) | up %s</code>\n\n",
		html.EscapeString(snap.OS), html.EscapeString(snap.Arch), snap.CPUCores, html.EscapeString(snap.UptimeStr)))
	b.WriteString(fmt.Sprintf("<b>Load:</b> <code>%.2f  %.2f  %.2f</code> (1m/5m/15m)\n",
		snap.Load.Load1, snap.Load.Load5, snap.Load.Load15))
	b.WriteString(fmt.Sprintf("<b>RAM :</b> <code>[%s] %5.1f%%</code> (%d / %d MiB)\n",
		sysinfo.RenderBar(snap.Memory.UsedPercent, 12), snap.Memory.UsedPercent, snap.Memory.UsedMiB, snap.Memory.TotalMiB))
	b.WriteString(fmt.Sprintf("<b>Disk:</b> <code>[%s] %5.1f%%</code> (%.1f / %.1f GiB on %s)\n",
		sysinfo.RenderBar(snap.Disk.UsedPercent, 12), snap.Disk.UsedPercent, snap.Disk.UsedGiB, snap.Disk.TotalGiB, html.EscapeString(snap.Disk.Path)))

	dockerCtx, cancel := context.WithTimeout(ctx, cmd.Cfg.CmdTimeout)
	defer cancel()
	containers, derr := cmd.Inspector.ListContainers(dockerCtx)
	if derr != nil {
		b.WriteString("\n<b>Docker:</b> unavailable or daemon stopped\n")
	} else {
		running := 0
		for _, c := range containers {
			if strings.EqualFold(c.State, "running") {
				running++
			}
		}
		b.WriteString(fmt.Sprintf("\n<b>Docker:</b> %d running / %d total\n", running, len(containers)))
	}

	b.WriteString(fmt.Sprintf("<i>Updated %s UTC | Blocked attempts: %d</i>",
		snap.Timestamp.Format("15:04:05"), cmd.BlockedCount()))

	return b.String(), mainMenuKeyboard()
}

func (cmd *Commander) renderDisk() (string, *InlineKeyboardMarkup) {
	disk, err := sysinfo.ReadDisk(cmd.Cfg.WatchDiskPath)
	if err != nil {
		return fmt.Sprintf("<b>Disk Probe Error</b>\n<code>%s</code>", html.EscapeString(err.Error())), mainMenuKeyboard()
	}
	var b strings.Builder
	b.WriteString("<b>Storage Report</b>\n\n")
	b.WriteString(fmt.Sprintf("<b>Mount:</b> <code>%s</code>\n", html.EscapeString(disk.Path)))
	b.WriteString(fmt.Sprintf("<b>Usage:</b> <code>[%s] %.1f%%</code>\n", sysinfo.RenderBar(disk.UsedPercent, 14), disk.UsedPercent))
	b.WriteString(fmt.Sprintf("<b>Used :</b> <code>%.2f GiB</code>\n", disk.UsedGiB))
	b.WriteString(fmt.Sprintf("<b>Free :</b> <code>%.2f GiB</code>\n", disk.FreeGiB))
	b.WriteString(fmt.Sprintf("<b>Total:</b> <code>%.2f GiB</code>\n", disk.TotalGiB))
	b.WriteString(fmt.Sprintf("<i>Alert threshold: %.0f%%</i>", cmd.Cfg.AlertDiskPercent))
	return b.String(), mainMenuKeyboard()
}

func (cmd *Commander) renderDocker(ctx context.Context) (string, *InlineKeyboardMarkup) {
	dctx, cancel := context.WithTimeout(ctx, cmd.Cfg.CmdTimeout)
	defer cancel()
	containers, err := cmd.Inspector.ListContainers(dctx)
	if err != nil {
		return fmt.Sprintf("<b>Docker Inspector</b>\n<code>%s</code>", html.EscapeString(err.Error())), mainMenuKeyboard()
	}
	if len(containers) == 0 {
		return "<b>Docker Inspector</b>\nNo containers found on host.", mainMenuKeyboard()
	}

	var b strings.Builder
	b.WriteString("<b>Docker Containers</b>\n\n")

	var rows [][]InlineKeyboardButton
	limit := len(containers)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		c := containers[i]
		badge := "[DOWN]"
		if strings.EqualFold(c.State, "running") {
			badge = "[UP]"
		}
		b.WriteString(fmt.Sprintf("<code>%s</code> <b>%s</b>\n<i>%s - %s</i>\n\n",
			badge, html.EscapeString(c.Names), html.EscapeString(c.Image), html.EscapeString(c.Status)))

		btnRow := []InlineKeyboardButton{
			{Text: "Logs: " + truncateLabel(c.Names, 16), CallbackData: "logs:" + c.Names},
		}
		if cmd.Inspector.CanRestart(c.Names) {
			btnRow = append(btnRow, InlineKeyboardButton{
				Text:         "Restart " + truncateLabel(c.Names, 14),
				CallbackData: "ask_restart:" + c.Names,
			})
		}
		rows = append(rows, btnRow)
	}
	rows = append(rows, mainNavRow())
	return b.String(), &InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (cmd *Commander) renderServices(ctx context.Context) (string, *InlineKeyboardMarkup) {
	if len(cmd.Cfg.AllowedServices) == 0 {
		return "<b>Systemd Services</b>\nNo services configured in <code>ALLOWED_SERVICES</code>.", mainMenuKeyboard()
	}
	sctx, cancel := context.WithTimeout(ctx, cmd.Cfg.CmdTimeout)
	defer cancel()
	statuses := cmd.Inspector.CheckServices(sctx, cmd.Cfg.AllowedServices)

	var b strings.Builder
	b.WriteString("<b>Systemd Service Status</b>\n\n")
	for _, s := range statuses {
		marker := "[WARN]"
		if s.Active == "active" {
			marker = "[OK]"
		}
		b.WriteString(fmt.Sprintf("<code>%s</code> <b>%s</b>: <code>%s</code>\n",
			marker, html.EscapeString(s.Name), html.EscapeString(s.Active)))
	}
	return b.String(), mainMenuKeyboard()
}

func (cmd *Commander) renderLogs(ctx context.Context, container string, lines int) (string, *InlineKeyboardMarkup) {
	lctx, cancel := context.WithTimeout(ctx, cmd.Cfg.CmdTimeout)
	defer cancel()
	out, err := cmd.Inspector.TailLogs(lctx, container, lines)
	if err != nil {
		return fmt.Sprintf("<b>Logs Error (%s)</b>\n<code>%s</code>",
			html.EscapeString(container), html.EscapeString(err.Error())), dockerNavKeyboard()
	}
	if out == "" {
		out = "(empty log output)"
	}
	if len(out) > 3000 {
		out = "...(truncated)\n" + out[len(out)-3000:]
	}
	text := fmt.Sprintf("<b>Logs: %s (last %d lines)</b>\n<pre>%s</pre>",
		html.EscapeString(container), lines, html.EscapeString(out))
	return text, dockerNavKeyboard()
}

func (cmd *Commander) renderRestartPrompt(container string) (string, *InlineKeyboardMarkup) {
	if !cmd.Inspector.CanRestart(container) {
		return fmt.Sprintf("<b>Action Denied</b>\nContainer <code>%s</code> is not in <code>ALLOWED_CONTAINERS</code>.",
			html.EscapeString(container)), dockerNavKeyboard()
	}
	text := fmt.Sprintf("<b>Confirm Container Restart</b>\nAre you sure you want to restart <code>%s</code>?",
		html.EscapeString(container))
	kb := &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			{
				{Text: "Confirm Restart", CallbackData: "confirm_restart:" + container},
				{Text: "Cancel", CallbackData: "cmd:docker"},
			},
		},
	}
	return text, kb
}

func (cmd *Commander) executeRestart(ctx context.Context, container string) (string, *InlineKeyboardMarkup) {
	rctx, cancel := context.WithTimeout(ctx, cmd.Cfg.CmdTimeout)
	defer cancel()
	if err := cmd.Inspector.RestartContainer(rctx, container); err != nil {
		return fmt.Sprintf("<b>Restart Failed</b>\n<code>%s</code>", html.EscapeString(err.Error())), dockerNavKeyboard()
	}
	return fmt.Sprintf("<b>Restart Executed</b>\nContainer <code>%s</code> restarted cleanly.", html.EscapeString(container)), dockerNavKeyboard()
}

// CheckAlerts evaluates current system metrics against configured thresholds with cooldown gating.
func (cmd *Commander) CheckAlerts(ctx context.Context, now time.Time) []string {
	snap, err := cmd.Collect(cmd.Cfg.WatchDiskPath)
	if err != nil {
		return nil
	}
	var alerts []string
	if cmd.Cfg.AlertLoadThresh > 0 && snap.Load.Load1 >= cmd.Cfg.AlertLoadThresh {
		if cmd.allowAlert("load", now) {
			alerts = append(alerts, fmt.Sprintf("High CPU Load on <b>%s</b>: <code>%.2f</code> (threshold %.2f)",
				html.EscapeString(snap.Hostname), snap.Load.Load1, cmd.Cfg.AlertLoadThresh))
		}
	}
	if cmd.Cfg.AlertMemPercent > 0 && snap.Memory.UsedPercent >= cmd.Cfg.AlertMemPercent {
		if cmd.allowAlert("mem", now) {
			alerts = append(alerts, fmt.Sprintf("High RAM Usage on <b>%s</b>: <code>%.1f%%</code> (%d/%d MiB)",
				html.EscapeString(snap.Hostname), snap.Memory.UsedPercent, snap.Memory.UsedMiB, snap.Memory.TotalMiB))
		}
	}
	if cmd.Cfg.AlertDiskPercent > 0 && snap.Disk.UsedPercent >= cmd.Cfg.AlertDiskPercent {
		if cmd.allowAlert("disk", now) {
			alerts = append(alerts, fmt.Sprintf("Low Disk Space on <b>%s</b> (%s): <code>%.1f%%</code> used",
				html.EscapeString(snap.Hostname), html.EscapeString(snap.Disk.Path), snap.Disk.UsedPercent))
		}
	}

	if len(alerts) > 0 && cmd.TG != nil && cmd.Cfg.BotToken != "" {
		msg := "<b>OPS WATCHDOG ALERT</b>\n\n" + strings.Join(alerts, "\n")
		for _, adminID := range cmd.Cfg.OrderedAllowedIDs() {
			_ = cmd.TG.SendMessage(ctx, adminID, msg, mainMenuKeyboard())
		}
	}
	return alerts
}

func (cmd *Commander) allowAlert(key string, now time.Time) bool {
	cmd.mu.Lock()
	defer cmd.mu.Unlock()
	last, ok := cmd.lastAlerts[key]
	if ok && now.Sub(last) < cmd.Cfg.AlertCooldown {
		return false
	}
	cmd.lastAlerts[key] = now
	return true
}

func (cmd *Commander) runWatchdog(ctx context.Context) {
	ticker := time.NewTicker(cmd.Cfg.AlertInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticker.C:
			cmd.CheckAlerts(ctx, t)
		}
	}
}

func mainNavRow() []InlineKeyboardButton {
	return []InlineKeyboardButton{
		{Text: "Status", CallbackData: "cmd:status"},
		{Text: "Docker", CallbackData: "cmd:docker"},
		{Text: "Disk", CallbackData: "cmd:disk"},
		{Text: "Services", CallbackData: "cmd:services"},
	}
}

func mainMenuKeyboard() *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{mainNavRow()},
	}
}

func dockerNavKeyboard() *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			{
				{Text: "Back to Docker", CallbackData: "cmd:docker"},
				{Text: "Host Status", CallbackData: "cmd:status"},
			},
		},
	}
}

func truncateLabel(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-2] + ".."
}

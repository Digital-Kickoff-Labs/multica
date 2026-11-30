package pushnotify

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/inbox"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

const (
	// queueSize bounds pending deliveries. The bus calls handlers
	// synchronously on the request goroutine, so a slow push service must
	// never back up into API latency: when the queue is full a notification
	// is dropped (the in-app inbox still has it).
	queueSize   = 512
	workerCount = 2
	sendTimeout = 20 * time.Second

	titleMaxRunes = 120
	bodyMaxRunes  = 240

	// Preference keys shared with web/desktop.
	systemNotificationsPref = "system_notifications"
	chatRepliesPref         = "chat_replies"
)

// Store is the database surface the notifier needs.
type Store interface {
	ListPushDeviceTokensByUser(ctx context.Context, userID pgtype.UUID) ([]string, error)
	DeletePushDevice(ctx context.Context, token string) error
	GetWorkspace(ctx context.Context, id pgtype.UUID) (db.Workspace, error)
	CountUnreadInboxByWorkspace(ctx context.Context, recipientID pgtype.UUID) ([]db.CountUnreadInboxByWorkspaceRow, error)
}

// PreferenceLoader returns a member's notification preferences in a
// workspace. Nil means every group keeps its default.
type PreferenceLoader func(ctx context.Context, workspaceID, userID pgtype.UUID) map[string]string

// linkPattern matches a Markdown link or image, capturing its text.
var linkPattern = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)

// delivery is one notification for one user, before it is fanned out to
// that user's devices.
type delivery struct {
	userID      pgtype.UUID
	workspaceID pgtype.UUID
	title       string
	body        string
	threadID    string
	data        map[string]any
	// mutedBy lists preference groups that suppress this notification
	// when set to "muted".
	mutedBy []string
}

// Notifier subscribes to the event bus and sends push notifications.
type Notifier struct {
	store  Store
	prefs  PreferenceLoader
	sender Sender
	logger *slog.Logger
	queue  chan delivery
}

// New builds a notifier. Call Register to attach it to a bus.
func New(store Store, prefs PreferenceLoader, sender Sender, logger *slog.Logger) *Notifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &Notifier{
		store:  store,
		prefs:  prefs,
		sender: sender,
		logger: logger,
		queue:  make(chan delivery, queueSize),
	}
}

// QueriesPreferenceLoader reads preferences with the inbox package's loader.
func QueriesPreferenceLoader(q *db.Queries) PreferenceLoader {
	return func(ctx context.Context, workspaceID, userID pgtype.UUID) map[string]string {
		prefs := inbox.LoadPreferences(ctx, q, workspaceID, []pgtype.UUID{userID})
		return prefs[util.UUIDToString(userID)]
	}
}

// Register subscribes to inbox:new and chat:done and starts the workers,
// which stop when ctx is done.
func (n *Notifier) Register(ctx context.Context, bus *events.Bus) {
	bus.Subscribe(protocol.EventInboxNew, n.handleInboxNew)
	bus.Subscribe(protocol.EventChatDone, n.handleChatDone)
	for range workerCount {
		go n.work(ctx)
	}
}

func (n *Notifier) enqueue(d delivery) {
	select {
	case n.queue <- d:
	default:
		n.logger.Warn("push: queue full, dropping notification",
			"user_id", util.UUIDToString(d.userID))
	}
}

func (n *Notifier) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-n.queue:
			sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
			n.deliver(sendCtx, d)
			cancel()
		}
	}
}

func (n *Notifier) handleInboxNew(e events.Event) {
	if d, ok := inboxDelivery(e); ok {
		n.enqueue(d)
	}
}

func (n *Notifier) handleChatDone(e events.Event) {
	if d, ok := chatDelivery(e); ok {
		n.enqueue(d)
	}
}

// inboxDelivery turns an inbox:new event into a delivery for its member
// recipient. Agent recipients and malformed payloads yield nothing.
func inboxDelivery(e events.Event) (delivery, bool) {
	payload, ok := e.Payload.(map[string]any)
	if !ok {
		return delivery{}, false
	}
	item, ok := payload["item"].(map[string]any)
	if !ok {
		return delivery{}, false
	}
	if rt, _ := item["recipient_type"].(string); rt != "member" {
		return delivery{}, false
	}
	recipient, err := util.ParseUUID(stringField(item, "recipient_id"))
	if err != nil || !recipient.Valid {
		return delivery{}, false
	}
	workspace, err := util.ParseUUID(stringField(item, "workspace_id"))
	if err != nil || !workspace.Valid {
		return delivery{}, false
	}
	title := clean(stringField(item, "title"), titleMaxRunes)
	body := clean(stringField(item, "body"), bodyMaxRunes)
	if title == "" && body == "" {
		return delivery{}, false
	}
	itemID := stringField(item, "id")
	issueID := stringField(item, "issue_id")
	data := map[string]any{
		"kind":         "inbox",
		"workspace_id": util.UUIDToString(workspace),
		"inbox_id":     itemID,
	}
	threadID := "inbox:" + itemID
	if issueID != "" {
		data["issue_id"] = issueID
		threadID = "issue:" + issueID
	}
	if commentID := detailString(item["details"], "comment_id"); commentID != "" {
		data["comment_id"] = commentID
	}
	return delivery{
		userID:      recipient,
		workspaceID: workspace,
		title:       title,
		body:        body,
		threadID:    threadID,
		data:        data,
		mutedBy:     []string{systemNotificationsPref},
	}, true
}

// chatDelivery turns a chat:done event the server marked as alert-worthy
// into a delivery for the session owner.
func chatDelivery(e events.Event) (delivery, bool) {
	var p protocol.ChatDonePayload
	switch v := e.Payload.(type) {
	case protocol.ChatDonePayload:
		p = v
	case *protocol.ChatDonePayload:
		if v == nil {
			return delivery{}, false
		}
		p = *v
	default:
		return delivery{}, false
	}
	if p.Notification == nil || e.ChatSessionOwnerID == "" {
		return delivery{}, false
	}
	owner, err := util.ParseUUID(e.ChatSessionOwnerID)
	if err != nil || !owner.Valid {
		return delivery{}, false
	}
	workspace, err := util.ParseUUID(p.Notification.WorkspaceID)
	if err != nil || !workspace.Valid {
		return delivery{}, false
	}
	body := clean(stripMarkdown(p.Content), bodyMaxRunes)
	return delivery{
		userID:      owner,
		workspaceID: workspace,
		title:       clean(p.Notification.Title, titleMaxRunes),
		body:        body,
		threadID:    "chat:" + p.ChatSessionID,
		data: map[string]any{
			"kind":            "chat",
			"workspace_id":    util.UUIDToString(workspace),
			"chat_session_id": p.ChatSessionID,
			"message_id":      p.MessageID,
		},
		mutedBy: []string{systemNotificationsPref, chatRepliesPref},
	}, true
}

func (n *Notifier) deliver(ctx context.Context, d delivery) {
	tokens, err := n.store.ListPushDeviceTokensByUser(ctx, d.userID)
	if err != nil {
		n.logger.WarnContext(ctx, "push: list device tokens failed", "error", err)
		return
	}
	if len(tokens) == 0 {
		return
	}
	if n.prefs != nil {
		prefs := n.prefs(ctx, d.workspaceID, d.userID)
		for _, key := range d.mutedBy {
			if prefs[key] == "muted" {
				return
			}
		}
	}
	if ws, err := n.store.GetWorkspace(ctx, d.workspaceID); err == nil {
		d.data["workspace_slug"] = ws.Slug
	}
	badge := n.unreadTotal(ctx, d.userID)

	messages := make([]Message, 0, len(tokens))
	for _, token := range tokens {
		messages = append(messages, Message{
			To:       token,
			Title:    d.title,
			Body:     d.body,
			Data:     d.data,
			Sound:    "default",
			Badge:    badge,
			ThreadID: d.threadID,
			Priority: "high",
		})
	}
	tickets, err := n.sender.Send(ctx, messages)
	if err != nil {
		n.logger.WarnContext(ctx, "push: send failed", "error", err)
	}
	for i, ticket := range tickets {
		if i >= len(messages) {
			break
		}
		if ticket.DeviceNotRegistered() {
			if err := n.store.DeletePushDevice(ctx, messages[i].To); err != nil {
				n.logger.WarnContext(ctx, "push: delete stale token failed", "error", err)
			}
		} else if ticket.Status == "error" {
			n.logger.WarnContext(ctx, "push: ticket error",
				"error", ticket.Details.Error, "message", ticket.Message)
		}
	}
}

// unreadTotal is the account-wide unread count the app icon badge shows,
// matching the mobile unread summary. Nil leaves the badge unchanged.
func (n *Notifier) unreadTotal(ctx context.Context, userID pgtype.UUID) *int {
	rows, err := n.store.CountUnreadInboxByWorkspace(ctx, userID)
	if err != nil {
		return nil
	}
	total := 0
	for _, r := range rows {
		total += int(r.Count)
	}
	return &total
}

func stringField(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case *string:
		if v != nil {
			return *v
		}
	}
	return ""
}

// detailString reads one string field from an inbox item's details, which
// arrive as raw JSON or, after a serialization round trip, as a map.
func detailString(details any, key string) string {
	switch v := details.(type) {
	case map[string]any:
		s, _ := v[key].(string)
		return s
	case json.RawMessage:
		var m map[string]any
		if json.Unmarshal(v, &m) == nil {
			s, _ := m[key].(string)
			return s
		}
	case []byte:
		var m map[string]any
		if json.Unmarshal(v, &m) == nil {
			s, _ := m[key].(string)
			return s
		}
	}
	return ""
}

// clean collapses whitespace and truncates to maxRunes, adding an ellipsis.
func clean(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, maxRunes)
}

func truncate(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// stripMarkdown removes the markup a notification banner would show
// literally: fenced code, emphasis markers, headings and link targets.
func stripMarkdown(s string) string {
	var b strings.Builder
	inFence := false
	for line := range strings.SplitSeq(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#> ")
		trimmed = strings.TrimPrefix(trimmed, "- ")
		trimmed = strings.TrimPrefix(trimmed, "* ")
		b.WriteString(trimmed)
		b.WriteString(" ")
	}
	out := b.String()
	out = linkPattern.ReplaceAllString(out, "$1")
	out = strings.NewReplacer("**", "", "__", "", "`", "", "~~", "").Replace(out)
	return out
}

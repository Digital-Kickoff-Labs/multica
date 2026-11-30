package pushnotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/events"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

const (
	testUser      = "11111111-1111-1111-1111-111111111111"
	testWorkspace = "22222222-2222-2222-2222-222222222222"
	testIssue     = "33333333-3333-3333-3333-333333333333"
)

func inboxEvent(recipientType string) events.Event {
	body := "Can you   take a look?"
	issue := testIssue
	return events.Event{
		Type: protocol.EventInboxNew,
		Payload: map[string]any{"item": map[string]any{
			"id":             "item-1",
			"workspace_id":   testWorkspace,
			"recipient_type": recipientType,
			"recipient_id":   testUser,
			"title":          "Fix login",
			"body":           &body,
			"issue_id":       &issue,
			"details":        json.RawMessage(`{"comment_id":"c1"}`),
		}},
	}
}

func TestInboxDeliveryForMember(t *testing.T) {
	d, ok := inboxDelivery(inboxEvent("member"))
	if !ok {
		t.Fatal("expected a delivery for a member recipient")
	}
	if d.title != "Fix login" || d.body != "Can you take a look?" {
		t.Fatalf("unexpected text: %q / %q", d.title, d.body)
	}
	if d.data["issue_id"] != testIssue || d.data["inbox_id"] != "item-1" || d.data["kind"] != "inbox" {
		t.Fatalf("unexpected data: %v", d.data)
	}
	if d.data["comment_id"] != "c1" {
		t.Fatalf("comment id missing: %v", d.data)
	}
	if d.threadID != "issue:"+testIssue {
		t.Fatalf("thread id = %q", d.threadID)
	}
}

func TestInboxDeliverySkipsAgents(t *testing.T) {
	if _, ok := inboxDelivery(inboxEvent("agent")); ok {
		t.Fatal("agent recipients must not get a push")
	}
}

func TestChatDeliveryRequiresNotification(t *testing.T) {
	e := events.Event{
		Type:               protocol.EventChatDone,
		ChatSessionOwnerID: testUser,
		Payload:            protocol.ChatDonePayload{ChatSessionID: "s1", Content: "done"},
	}
	if _, ok := chatDelivery(e); ok {
		t.Fatal("a chat:done without notification must not push")
	}
	e.Payload = protocol.ChatDonePayload{
		ChatSessionID: "s1",
		MessageID:     "m1",
		Content:       "## Result\n\nSee [the PR](https://example.com/pr) and **merge** it.\n```go\nfmt.Println()\n```",
		Notification:  &protocol.ChatReplyNotification{WorkspaceID: testWorkspace, Title: "Deploy"},
	}
	d, ok := chatDelivery(e)
	if !ok {
		t.Fatal("expected a chat delivery")
	}
	if d.title != "Deploy" {
		t.Fatalf("title = %q", d.title)
	}
	if d.body != "Result See the PR and merge it." {
		t.Fatalf("body = %q", d.body)
	}
	if d.data["chat_session_id"] != "s1" || d.data["kind"] != "chat" {
		t.Fatalf("data = %v", d.data)
	}
}

func TestTruncateAddsEllipsis(t *testing.T) {
	if got := clean("éééééé", 4); got != "ééé…" {
		t.Fatalf("got %q", got)
	}
	if got := clean("short", 10); got != "short" {
		t.Fatalf("got %q", got)
	}
}

func TestIsExpoPushToken(t *testing.T) {
	for token, want := range map[string]bool{
		"ExponentPushToken[abc]": true,
		"ExpoPushToken[abc]":     true,
		"abc":                    false,
		"ExponentPushToken[abc":  false,
	} {
		if got := IsExpoPushToken(token); got != want {
			t.Errorf("IsExpoPushToken(%q) = %v", token, got)
		}
	}
}

type fakeStore struct {
	tokens  []string
	deleted []string
}

func (s *fakeStore) ListPushDeviceTokensByUser(context.Context, pgtype.UUID) ([]string, error) {
	return s.tokens, nil
}

func (s *fakeStore) DeletePushDevice(_ context.Context, token string) error {
	s.deleted = append(s.deleted, token)
	return nil
}

func (s *fakeStore) GetWorkspace(context.Context, pgtype.UUID) (db.Workspace, error) {
	return db.Workspace{Slug: "acme"}, nil
}

func (s *fakeStore) CountUnreadInboxByWorkspace(context.Context, pgtype.UUID) ([]db.CountUnreadInboxByWorkspaceRow, error) {
	return []db.CountUnreadInboxByWorkspaceRow{{Count: 2}, {Count: 3}}, nil
}

type fakeSender struct {
	sent    []Message
	tickets []Ticket
}

func (s *fakeSender) Send(_ context.Context, messages []Message) ([]Ticket, error) {
	s.sent = append(s.sent, messages...)
	return s.tickets, nil
}

func testDelivery(t *testing.T) delivery {
	t.Helper()
	d, ok := inboxDelivery(inboxEvent("member"))
	if !ok {
		t.Fatal("expected delivery")
	}
	return d
}

func TestDeliverFansOutAndDropsUnregisteredTokens(t *testing.T) {
	store := &fakeStore{tokens: []string{"ExpoPushToken[a]", "ExpoPushToken[b]"}}
	var gone Ticket
	gone.Status = "error"
	gone.Details.Error = "DeviceNotRegistered"
	sender := &fakeSender{tickets: []Ticket{{Status: "ok"}, gone}}
	n := New(store, nil, sender, nil)

	n.deliver(context.Background(), testDelivery(t))

	if len(sender.sent) != 2 {
		t.Fatalf("sent %d messages, want 2", len(sender.sent))
	}
	msg := sender.sent[0]
	if msg.Badge == nil || *msg.Badge != 5 {
		t.Fatalf("badge = %v, want 5", msg.Badge)
	}
	if msg.Data["workspace_slug"] != "acme" {
		t.Fatalf("data = %v", msg.Data)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "ExpoPushToken[b]" {
		t.Fatalf("deleted = %v", store.deleted)
	}
}

func TestDeliverRespectsMutedSystemNotifications(t *testing.T) {
	store := &fakeStore{tokens: []string{"ExpoPushToken[a]"}}
	sender := &fakeSender{}
	muted := func(context.Context, pgtype.UUID, pgtype.UUID) map[string]string {
		return map[string]string{systemNotificationsPref: "muted"}
	}
	New(store, muted, sender, nil).deliver(context.Background(), testDelivery(t))
	if len(sender.sent) != 0 {
		t.Fatalf("muted member received %d messages", len(sender.sent))
	}
}

func TestExpoClientSend(t *testing.T) {
	var gotAuth string
	var gotMessages []Message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotMessages); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = w.Write([]byte(`{"data":[{"status":"error","details":{"error":"DeviceNotRegistered"}}]}`))
	}))
	defer srv.Close()

	c := NewExpoClient("secret")
	c.URL = srv.URL
	tickets, err := c.Send(context.Background(), []Message{{To: "ExpoPushToken[a]", Title: "Hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if len(gotMessages) != 1 || gotMessages[0].Title != "Hi" {
		t.Fatalf("messages = %v", gotMessages)
	}
	if len(tickets) != 1 || !tickets[0].DeviceNotRegistered() {
		t.Fatalf("tickets = %v", tickets)
	}
}

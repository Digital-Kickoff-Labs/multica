// Package pushnotify delivers mobile push notifications through the Expo push
// service for new inbox items and completed chat replies.
package pushnotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultExpoPushURL is Expo's public send endpoint.
const DefaultExpoPushURL = "https://exp.host/--/api/v2/push/send"

// expoBatchLimit is the most messages Expo accepts in one request.
const expoBatchLimit = 100

// Message is one notification for one device token.
type Message struct {
	To       string         `json:"to"`
	Title    string         `json:"title,omitempty"`
	Body     string         `json:"body,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	Sound    string         `json:"sound,omitempty"`
	Badge    *int           `json:"badge,omitempty"`
	ThreadID string         `json:"threadId,omitempty"`
	Priority string         `json:"priority,omitempty"`
}

// Ticket is Expo's per-message answer, in request order.
type Ticket struct {
	Status  string `json:"status"`
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	Details struct {
		Error string `json:"error,omitempty"`
	} `json:"details"`
}

// DeviceNotRegistered reports whether Expo says the token can never receive
// notifications again (app uninstalled, token rotated).
func (t Ticket) DeviceNotRegistered() bool {
	return t.Status == "error" && t.Details.Error == "DeviceNotRegistered"
}

// Sender sends messages and returns one ticket per message, in order.
type Sender interface {
	Send(ctx context.Context, messages []Message) ([]Ticket, error)
}

// ExpoClient talks to the Expo push service.
type ExpoClient struct {
	URL         string
	AccessToken string
	HTTP        *http.Client
}

// NewExpoClient builds a client for Expo's public endpoint. accessToken is
// optional; it is required only when the Expo project enforces push security.
func NewExpoClient(accessToken string) *ExpoClient {
	return &ExpoClient{
		URL:         DefaultExpoPushURL,
		AccessToken: strings.TrimSpace(accessToken),
		HTTP:        &http.Client{Timeout: 15 * time.Second},
	}
}

// Send posts messages in batches of at most expoBatchLimit.
func (c *ExpoClient) Send(ctx context.Context, messages []Message) ([]Ticket, error) {
	tickets := make([]Ticket, 0, len(messages))
	for start := 0; start < len(messages); start += expoBatchLimit {
		end := min(start+expoBatchLimit, len(messages))
		batch, err := c.sendBatch(ctx, messages[start:end])
		if err != nil {
			return tickets, err
		}
		tickets = append(tickets, batch...)
	}
	return tickets, nil
}

func (c *ExpoClient) sendBatch(ctx context.Context, messages []Message) ([]Ticket, error) {
	body, err := json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("expo push: status %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var parsed struct {
		Data []Ticket `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("expo push: decode response: %w", err)
	}
	if len(parsed.Data) != len(messages) {
		return nil, fmt.Errorf("expo push: got %d tickets for %d messages", len(parsed.Data), len(messages))
	}
	return parsed.Data, nil
}

// IsExpoPushToken reports whether token has the shape Expo issues.
func IsExpoPushToken(token string) bool {
	if len(token) > 200 || !strings.HasSuffix(token, "]") {
		return false
	}
	return strings.HasPrefix(token, "ExponentPushToken[") || strings.HasPrefix(token, "ExpoPushToken[")
}

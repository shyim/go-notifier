package microsoftteams

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/shyim/go-notifier"
)

func TestWorkflowSendAdaptiveCard(t *testing.T) {
	var receivedBody []byte
	var receivedRequest *http.Request

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedRequest = r
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	transport := NewTransport(server.URL+"/workflows/abc/triggers/manual/paths/invoke?api-version=1&sig=secret", server.Client())
	opts := NewOptions().
		Title("Alert").
		Subtitle("System Status").
		Text("All systems operational").
		AddOpenUriAction("View Dashboard", "https://example.com/dashboard")
	msg := notifier.NewChatMessage("Status Update").WithOptions("microsoftteams", opts)

	sent, err := transport.Send(context.Background(), msg)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if sent == nil {
		t.Fatal("expected SentMessage, got nil")
	}
	if receivedRequest.Method != http.MethodPost {
		t.Errorf("expected POST, got %s", receivedRequest.Method)
	}
	if receivedRequest.Header.Get("Content-Type") != "application/json" {
		t.Errorf("unexpected content type: %s", receivedRequest.Header.Get("Content-Type"))
	}

	var body map[string]any
	if err := json.Unmarshal(receivedBody, &body); err != nil {
		t.Fatalf("failed to unmarshal request body: %v", err)
	}
	if body["type"] != "message" {
		t.Errorf("expected envelope type 'message', got: %v", body["type"])
	}
	if _, hasText := body["text"]; hasText {
		t.Error("workflow payload should not have legacy text field")
	}

	attachments, ok := body["attachments"].([]any)
	if !ok || len(attachments) != 1 {
		t.Fatalf("expected 1 attachment, got: %v", body["attachments"])
	}
	attachment := attachments[0].(map[string]any)
	if attachment["contentType"] != "application/vnd.microsoft.card.adaptive" {
		t.Errorf("unexpected contentType: %v", attachment["contentType"])
	}
	card := attachment["content"].(map[string]any)
	if card["type"] != "AdaptiveCard" {
		t.Errorf("expected AdaptiveCard, got: %v", card["type"])
	}
	if card["$schema"] != adaptiveCardSchema {
		t.Errorf("unexpected schema: %v", card["$schema"])
	}
	if card["version"] != adaptiveCardVersion {
		t.Errorf("unexpected version: %v", card["version"])
	}

	blocks := card["body"].([]any)
	texts := make([]string, 0, len(blocks))
	for _, raw := range blocks {
		block := raw.(map[string]any)
		if block["type"] != "TextBlock" {
			t.Errorf("expected TextBlock, got: %v", block["type"])
		}
		texts = append(texts, block["text"].(string))
	}
	expectedTexts := []string{"Alert", "Status Update", "System Status", "All systems operational"}
	if len(texts) != len(expectedTexts) {
		t.Fatalf("expected %d text blocks, got %d: %v", len(expectedTexts), len(texts), texts)
	}
	for i, expected := range expectedTexts {
		if texts[i] != expected {
			t.Errorf("text block %d: expected %q, got %q", i, expected, texts[i])
		}
	}

	actions, ok := card["actions"].([]any)
	if !ok || len(actions) != 1 {
		t.Fatalf("expected 1 action, got: %v", card["actions"])
	}
	action := actions[0].(map[string]any)
	if action["type"] != "Action.OpenUrl" || action["title"] != "View Dashboard" || action["url"] != "https://example.com/dashboard" {
		t.Errorf("unexpected action: %v", action)
	}
}

func TestWorkflowSendSimpleMessage(t *testing.T) {
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	transport := NewTransport(server.URL+"/workflows/test", server.Client())
	if _, err := transport.Send(context.Background(), notifier.NewChatMessage("Hello Teams!")); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var body map[string]any
	if err := json.Unmarshal(receivedBody, &body); err != nil {
		t.Fatalf("failed to unmarshal request body: %v", err)
	}
	card := body["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
	blocks := card["body"].([]any)
	if len(blocks) != 1 || blocks[0].(map[string]any)["text"] != "Hello Teams!" {
		t.Errorf("unexpected card body: %v", card["body"])
	}
}

func TestWorkflowActions(t *testing.T) {
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := NewTransport(server.URL+"/workflows/test", server.Client())
	opts := NewOptions().
		Title("Deployment Alert").
		AddOpenUriAction("View Logs", "https://example.com/logs").
		AddHttpPostAction("Rollback", "https://example.com/rollback", map[string]any{"version": "1.2.3"})
	msg := notifier.NewChatMessage("Deployment completed").WithOptions("microsoftteams", opts)
	if _, err := transport.Send(context.Background(), msg); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var body map[string]any
	if err := json.Unmarshal(receivedBody, &body); err != nil {
		t.Fatalf("failed to unmarshal request body: %v", err)
	}
	card := body["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
	actions := card["actions"].([]any)
	if len(actions) != 2 {
		t.Fatalf("expected 2 actions, got: %d", len(actions))
	}
	httpAction := actions[1].(map[string]any)
	if httpAction["type"] != "Action.Http" || httpAction["method"] != "POST" || httpAction["url"] != "https://example.com/rollback" {
		t.Errorf("unexpected HTTP action: %v", httpAction)
	}
}

func TestWorkflowSuccessStatuses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent} {
		client := newMockClient(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
		})
		transport := NewTransport("https://prod-00.westus.logic.azure.com/workflows/test", client)
		if _, err := transport.Send(context.Background(), notifier.NewChatMessage("hello")); err != nil {
			t.Errorf("status %d should be accepted, got: %v", status, err)
		}
	}
}

func TestWorkflowFactory(t *testing.T) {
	allowedURLs := []string{
		"https://prod-00.westus.logic.azure.com/workflows/abc/triggers/manual/paths/invoke?api-version=1&sig=secret",
		"https://default-123.westeurope.api.powerplatform.com/powerautomate/automations/direct/workflows/abc/triggers/manual/paths/invoke?api-version=1",
		"https://outlook.office.com/webhook/abc123/IncomingWebhook/def456/ghi789",
		"https://tenant.webhook.office.com/webhookb2/abc/IncomingWebhook/def/ghi",
	}
	for _, webhookURL := range allowedURLs {
		transport, err := notifier.NewTransportFromDSN("microsoftteams://default?webhook_url=" + url.QueryEscape(webhookURL))
		if err != nil {
			t.Errorf("expected %q to be accepted, got: %v", webhookURL, err)
			continue
		}
		if transport.(*Transport).webhookURL != webhookURL {
			t.Errorf("webhook URL mismatch: expected %s, got %s", webhookURL, transport.(*Transport).webhookURL)
		}
		if strings.Contains(transport.String(), "secret") || strings.Contains(transport.String(), "/workflows") {
			t.Errorf("transport String leaks webhook path: %s", transport.String())
		}
	}

	invalidURLs := []string{
		"relative/path",
		"ftp://prod-00.westus.logic.azure.com/workflows/test",
		"http://prod-00.westus.logic.azure.com/workflows/test",
		"https:///workflows/test",
		"https://user:pass@prod-00.westus.logic.azure.com/workflows/test",
		"https://prod-00.westus.logic.azure.com/workflows/test#fragment",
		"https://example.com/workflows/test",
		"https://logic.azure.com.evil.com/workflows/test",
		"https://evil-logic.azure.com/workflows/test",
		":%",
	}
	for _, webhookURL := range invalidURLs {
		if _, err := notifier.NewTransportFromDSN("microsoftteams://default?webhook_url=" + url.QueryEscape(webhookURL)); err == nil {
			t.Errorf("expected %q to be rejected", webhookURL)
		}
	}
}

func TestWorkflowMessageIDFromResponseHeader(t *testing.T) {
	tests := []struct {
		name     string
		headers  map[string]string
		expected string
	}{
		{
			name:     "service request id",
			headers:  map[string]string{"x-ms-service-request-id": "service-id", "request-id": "request-id"},
			expected: "service-id",
		},
		{
			name:     "fallback request id",
			headers:  map[string]string{"request-id": "request-id"},
			expected: "request-id",
		},
		{
			name:     "no request id",
			headers:  map[string]string{},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newMockClient(func(r *http.Request) (*http.Response, error) {
				header := make(http.Header)
				for key, value := range tt.headers {
					header.Set(key, value)
				}
				return &http.Response{
					StatusCode: http.StatusAccepted,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     header,
				}, nil
			})
			transport := NewTransport("https://prod-00.westus.logic.azure.com/workflows/test", client)
			sent, err := transport.Send(context.Background(), notifier.NewChatMessage("hello"))
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if sent.GetMessageID() != tt.expected {
				t.Errorf("expected message ID %q, got %q", tt.expected, sent.GetMessageID())
			}
		})
	}
}

func newMockClient(roundTrip func(req *http.Request) (*http.Response, error)) *http.Client {
	return &http.Client{Transport: &mockRoundTripper{roundTripFunc: roundTrip}}
}

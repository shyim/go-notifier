package microsoftteams

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/shyim/go-notifier"
)

const (
	adaptiveCardContentType = "application/vnd.microsoft.card.adaptive"
	adaptiveCardSchema      = "https://adaptivecards.microsoft.com/schemas/adaptive-card.json"
	adaptiveCardVersion     = "1.4"
	fieldType               = "type"
)

// Transport sends messages via Microsoft Teams Webhook API.
type Transport struct {
	*notifier.AbstractTransport
	webhookURL string
	workflow   bool
}

// NewTransport creates a new Microsoft Teams transport.
func NewTransport(webhookURL string, client *http.Client) *Transport {
	if client == nil {
		client = http.DefaultClient
	}
	return &Transport{
		AbstractTransport: notifier.NewAbstractTransport(client),
		webhookURL:        webhookURL,
		workflow:          isWorkflowWebhookURL(webhookURL),
	}
}

func (t *Transport) String() string {
	if t.workflow {
		if u, err := url.Parse(t.webhookURL); err == nil && u.Host != "" {
			// Workflow paths contain credentials; only expose the host.
			return fmt.Sprintf("microsoftteams://%s", u.Host)
		}
	}
	endpoint := t.getEndpoint()
	return fmt.Sprintf("microsoftteams://%s", endpoint)
}

func (t *Transport) Supports(message notifier.MessageInterface) bool {
	_, ok := message.(*notifier.ChatMessage)
	return ok
}

func (t *Transport) Send(ctx context.Context, message notifier.MessageInterface) (*notifier.SentMessage, error) {
	chatMsg, ok := message.(*notifier.ChatMessage)
	if !ok {
		return nil, fmt.Errorf("microsoftteams: unsupported message type %T, expected ChatMessage", message)
	}

	options := make(map[string]any)
	if opts, ok := chatMsg.GetOptions("microsoftteams").(*Options); ok {
		options = opts.ToMap()
	}

	var payload map[string]any
	if t.workflow {
		payload = buildWorkflowPayload(chatMsg, options)
	} else {
		payload = buildLegacyPayload(chatMsg, options)
	}

	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("microsoftteams: marshal options: %w", err)
	}

	endpoint := t.webhookURL
	if endpoint == "" {
		endpoint = t.getEndpoint()
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, fmt.Errorf("microsoftteams: create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := t.AbstractTransport.GetClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("microsoftteams: send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Teams legacy connectors return 200 on success, workflow triggers return 202.
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("microsoftteams: API error (status %d): %s", resp.StatusCode, string(respBody))
	}

	sentMessage := notifier.NewSentMessage(message, t.String())
	if requestID := responseRequestID(resp); requestID != "" {
		sentMessage.SetMessageID(requestID)
	}
	return sentMessage, nil
}

func responseRequestID(resp *http.Response) string {
	if requestID := resp.Header.Get("x-ms-service-request-id"); requestID != "" {
		return requestID
	}
	return resp.Header.Get("request-id")
}

func (t *Transport) getEndpoint() string {
	endpoint := t.GetEndpoint()
	if endpoint == "" || endpoint == "localhost" {
		return "webhook.office.com"
	}
	return endpoint
}

func isEmptyValue(v any) bool {
	switch val := v.(type) {
	case string:
		return val == ""
	case []any:
		return len(val) == 0
	case map[string]any:
		return len(val) == 0
	case nil:
		return true
	default:
		return false
	}
}

func buildLegacyPayload(chatMsg *notifier.ChatMessage, options map[string]any) map[string]any {
	// Teams expects "text" field for simple messages
	// If no theme color or title is set, use simple text format
	if _, hasTitle := options["title"]; !hasTitle {
		options["text"] = chatMsg.GetSubject()
	} else {
		// Use MessageCard format for rich messages
		sections := []map[string]any{
			{
				"activityTitle":    chatMsg.GetSubject(),
				"activitySubtitle": options["subtitle"],
				"activityText":     options["text"],
			},
		}

		// Remove individual fields and use sections
		delete(options, "subtitle")
		delete(options, "text")

		options["sections"] = sections
	}

	// Filter out empty values
	filteredOptions := make(map[string]any)
	for k, v := range options {
		if !isEmptyValue(v) {
			filteredOptions[k] = v
		}
	}
	return filteredOptions
}

func buildWorkflowPayload(chatMsg *notifier.ChatMessage, options map[string]any) map[string]any {
	body := make([]map[string]any, 0, 4)

	if title, _ := options["title"].(string); title != "" {
		body = append(body, textBlock(title, "Large", "Bolder", false))
	}
	if subject := chatMsg.GetSubject(); subject != "" {
		body = append(body, textBlock(subject, "Medium", "Bolder", false))
	}
	if subtitle, _ := options["subtitle"].(string); subtitle != "" {
		body = append(body, textBlock(subtitle, "", "", true))
	}
	if text, _ := options["text"].(string); text != "" {
		body = append(body, textBlock(text, "", "", false))
	}

	card := map[string]any{
		"$schema": adaptiveCardSchema,
		fieldType: "AdaptiveCard",
		"version": adaptiveCardVersion,
		"body":    body,
	}
	if actions := workflowActions(options); len(actions) > 0 {
		card["actions"] = actions
	}

	return map[string]any{
		fieldType: "message",
		"attachments": []map[string]any{
			{
				"contentType": adaptiveCardContentType,
				"content":     card,
			},
		},
	}
}

func textBlock(text, size, weight string, subtle bool) map[string]any {
	block := map[string]any{
		fieldType: "TextBlock",
		"text":    text,
		"wrap":    true,
	}
	if size != "" {
		block["size"] = size
	}
	if weight != "" {
		block["weight"] = weight
	}
	if subtle {
		block["isSubtle"] = true
	}
	return block
}

func workflowActions(options map[string]any) []map[string]any {
	rawActions, ok := options["potentialAction"].([]map[string]any)
	if !ok {
		return nil
	}
	actions := make([]map[string]any, 0, len(rawActions))
	for _, raw := range rawActions {
		switch raw["@type"] {
		case "OpenUri":
			uri := actionTargetURI(raw["targets"])
			if uri == "" {
				continue
			}
			actions = append(actions, map[string]any{
				fieldType: "Action.OpenUrl",
				"title":   raw["name"],
				"url":     uri,
			})
		case "HttpPOST":
			actions = append(actions, map[string]any{
				fieldType: "Action.Http",
				"title":   raw["name"],
				"method":  "POST",
				"url":     raw["target"],
				"body":    raw["body"],
			})
		}
	}
	return actions
}

func actionTargetURI(rawTargets any) string {
	targets, ok := rawTargets.([]map[string]any)
	if !ok {
		return ""
	}
	for _, target := range targets {
		if uri, _ := target["uri"].(string); uri != "" {
			return uri
		}
	}
	return ""
}

func isWorkflowWebhookURL(webhookURL string) bool {
	u, err := url.Parse(webhookURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if matchesDomain(host, "logic.azure.com") || matchesDomain(host, "api.powerplatform.com") {
		return true
	}
	return strings.Contains(strings.ToLower(u.Path), "/workflows/")
}

func matchesDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

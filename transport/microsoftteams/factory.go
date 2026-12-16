package microsoftteams

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/shyim/go-notifier"
)

func init() {
	notifier.RegisterTransportFactory(NewTransportFactory(nil))
}

// TransportFactory creates Microsoft Teams transports from DSN.
type TransportFactory struct {
	client *http.Client
}

// NewTransportFactory creates a new Microsoft Teams transport factory.
func NewTransportFactory(client *http.Client) *TransportFactory {
	if client == nil {
		client = http.DefaultClient
	}
	return &TransportFactory{
		client: client,
	}
}

// Create creates a Microsoft Teams transport from a DSN.
// DSN format: microsoftteams://<webhook_id>@default?token=<token>
// Example: microsoftteams://abc123@default?token=def456/ghi789
//
// For incoming webhooks and Workflows: microsoftteams://default?webhook_url=<URL-encoded webhook URL>
// Example: microsoftteams://default?webhook_url=https%3A%2F%2Fprod-00.westus.logic.azure.com%2Fworkflows%2F...
//
// To get the webhook_id and token from your Teams webhook URL:
// https://outlook.office.com/webhook/abc123/IncomingWebhook/def456/ghi789
// webhook_id = abc123
// token = def456/ghi789
func (f *TransportFactory) Create(dsn *notifier.DSN) (notifier.TransportInterface, error) {
	scheme := dsn.GetScheme()
	if scheme != "microsoftteams" {
		return nil, fmt.Errorf("unsupported scheme: scheme \"%s\" not supported (supported: %s). DSN: %s", scheme, strings.Join(f.GetSupportedSchemes(), ", "), dsn.GetOriginalDSN())
	}

	if webhookURL := dsn.GetOption("webhook_url"); webhookURL != "" {
		if err := validateWebhookURL(webhookURL); err != nil {
			return nil, err
		}
		return NewTransport(webhookURL, f.client), nil
	}

	webhookID := dsn.GetUser()
	if webhookID == "" {
		return nil, fmt.Errorf("incomplete DSN: Missing webhook ID. DSN: %s", dsn.GetOriginalDSN())
	}

	token := dsn.GetOption("token")
	if token == "" {
		return nil, fmt.Errorf("missing required option: token")
	}

	// Construct the full webhook URL
	webhookURL := fmt.Sprintf("https://outlook.office.com/webhook/%s/IncomingWebhook/%s", webhookID, token)

	transport := NewTransport(webhookURL, f.client)

	return transport, nil
}

// Supports checks if the factory supports the given DSN.
func (f *TransportFactory) Supports(dsn *notifier.DSN) bool {
	for _, scheme := range f.GetSupportedSchemes() {
		if dsn.GetScheme() == scheme {
			return true
		}
	}
	return false
}

// GetSupportedSchemes returns the supported DSN schemes.
func (f *TransportFactory) GetSupportedSchemes() []string {
	return []string{"microsoftteams"}
}

func validateWebhookURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("microsoftteams: webhook_url must be an absolute HTTPS URL without user info or fragment")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !isAllowedWebhookHost(host) {
		return fmt.Errorf("microsoftteams: webhook_url host %q is not allowed", host)
	}
	return nil
}

func isAllowedWebhookHost(host string) bool {
	if host == "outlook.office.com" || host == "webhook.office.com" || strings.HasSuffix(host, ".webhook.office.com") {
		return true
	}
	return matchesDomain(host, "logic.azure.com") || matchesDomain(host, "api.powerplatform.com")
}

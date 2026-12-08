package trap

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/pkg/logger"
	"go.uber.org/zap"
)

// errWebhookRejected marks a response that sending the same request again will
// not change, such as a malformed payload or a revoked credential.
var errWebhookRejected = errors.New("webhook rejected the request")

// WebhookClient sends trap events to external webhook URLs
type WebhookClient struct {
	url        string
	maxRetries int
	timeout    time.Duration
	client     *http.Client
	formatter  WebhookFormatter
}

// NewWebhookClient creates a new webhook client with a platform-specific formatter.
func NewWebhookClient(url string, maxRetries int, timeoutSec int, formatter WebhookFormatter) *WebhookClient {
	if formatter == nil {
		formatter = &GenericFormatter{}
	}
	return &WebhookClient{
		url:        url,
		maxRetries: maxRetries,
		timeout:    time.Duration(timeoutSec) * time.Second,
		client: &http.Client{
			Timeout: time.Duration(timeoutSec) * time.Second,
		},
		formatter: formatter,
	}
}

// Send dispatches a trap event to the webhook URL with retry
func (w *WebhookClient) Send(event model.TrapEvent) {
	payload, err := w.formatter.Format(event)
	if err != nil {
		logger.Error("webhook_format_failed", zap.Error(err))
		return
	}

	_ = w.sendPayload(payload) // already logged
}

// sendPayload sends raw payload bytes to the webhook URL with retry. It returns
// the last error when no attempt got a 2xx response.
func (w *WebhookClient) sendPayload(payload []byte) error {
	contentType := w.formatter.ContentType()

	var lastErr error
	for attempt := 0; attempt <= w.maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(math.Pow(2, float64(attempt-1))) * time.Second
			logger.Warn("webhook_retry",
				zap.Int("attempt", attempt),
				zap.Duration("backoff", backoff))
			time.Sleep(backoff)
		}

		resp, err := w.client.Post(w.url, contentType, bytes.NewReader(payload))
		if err != nil {
			lastErr = withoutURL(err)
			logger.Error("webhook_request_failed",
				zap.Error(lastErr),
				zap.Int("attempt", attempt))
			continue
		}
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			logger.Info("webhook_sent_successfully",
				zap.String("url", redactURL(w.url)),
				zap.Int("status", resp.StatusCode),
				zap.Int("payload_bytes", len(payload)))
			return nil
		}

		lastErr = fmt.Errorf("webhook returned status %d", resp.StatusCode)
		if isRejection(resp.StatusCode) {
			lastErr = fmt.Errorf("%w: status %d", errWebhookRejected, resp.StatusCode)
		}
		logger.Error("webhook_non_2xx_status",
			zap.Int("status", resp.StatusCode),
			zap.Int("attempt", attempt))
	}

	logger.Error("webhook_failed_after_all_retries",
		zap.Error(lastErr),
		zap.String("url", redactURL(w.url)),
		zap.Int("retries", w.maxRetries))
	return lastErr
}

// isRejection reports whether status is a 4xx that is not worth retrying later.
func isRejection(status int) bool {
	return status >= 400 && status < 500 &&
		status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

// redactURL keeps only the scheme and host of a webhook URL. Telegram, Discord
// and Slack put the credential in the path, so the full URL must not be logged.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "[redacted]"
	}
	return u.Scheme + "://" + u.Host
}

// withoutURL strips the request URL that net/http embeds in its errors.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
	}
	return err
}

package trap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/metrics"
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

// SendOnce dispatches a single trap event attempt bounded by ctx without retrying.
// Used by interactive HTTP handlers that must finish within the server WriteTimeout.
func (w *WebhookClient) SendOnce(ctx context.Context, event model.TrapEvent) error {
	payload, err := w.formatter.Format(event)
	if err != nil {
		logger.Error("webhook_format_failed", zap.Error(err))
		return fmt.Errorf("format webhook payload: %w", err)
	}

	return w.postOnce(ctx, payload, 0)
}

// sendPayload sends raw payload bytes to the webhook URL with retry. It returns
// the last error when no attempt got a 2xx response.
func (w *WebhookClient) sendPayload(payload []byte) error {
	var lastErr error
	for attempt := 0; attempt <= w.maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(math.Pow(2, float64(attempt-1))) * time.Second
			logger.Warn("webhook_retry",
				zap.Int("attempt", attempt),
				zap.Duration("backoff", backoff))
			time.Sleep(backoff)
		}

		err := w.postOnce(context.Background(), payload, attempt)
		if err == nil {
			return nil
		}
		lastErr = err
		if errors.Is(err, errWebhookRejected) {
			return lastErr
		}
	}

	logger.Error("webhook_failed_after_all_retries",
		zap.Error(lastErr),
		zap.String("url", redactURL(w.url)),
		zap.Int("retries", w.maxRetries))
	return lastErr
}

// postOnce sends a single HTTP POST attempt bounded by ctx.
func (w *WebhookClient) postOnce(ctx context.Context, payload []byte, attempt int) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(payload))
	if err != nil {
		cleanErr := withoutURL(err)
		logger.Error("webhook_request_failed",
			zap.Error(cleanErr),
			zap.Int("attempt", attempt))
		return cleanErr
	}
	req.Header.Set("Content-Type", w.formatter.ContentType())

	resp, err := w.client.Do(req)
	if err != nil {
		cleanErr := withoutURL(err)
		logger.Error("webhook_request_failed",
			zap.Error(cleanErr),
			zap.Int("attempt", attempt))
		return cleanErr
	}
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		logger.Info("webhook_sent_successfully",
			zap.String("url", redactURL(w.url)),
			zap.Int("status", resp.StatusCode),
			zap.Int("payload_bytes", len(payload)))
		return nil
	}

	if isRejection(resp.StatusCode) {
		metrics.RecordWebhookRejected(resp.StatusCode)
		logger.Error("webhook_request_rejected",
			zap.String("url", redactURL(w.url)),
			zap.Int("status", resp.StatusCode),
			zap.Int("attempt", attempt))
		return fmt.Errorf("%w: status %d", errWebhookRejected, resp.StatusCode)
	}

	logger.Error("webhook_non_2xx_status",
		zap.Int("status", resp.StatusCode),
		zap.Int("attempt", attempt))
	return fmt.Errorf("webhook returned status %d", resp.StatusCode)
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

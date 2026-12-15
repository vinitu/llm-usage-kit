package kit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// push POSTs one remote_write body. It does not follow redirects, and its errors carry the
// status only.
func push(ctx context.Context, base *http.Client, cfg Config, userAgent string, body []byte) error {
	c := *base
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.MetricsURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("cannot build the request")
	}
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	req.Header.Set("User-Agent", userAgent)
	if cfg.MetricsUser != "" {
		req.SetBasicAuth(cfg.MetricsUser, cfg.MetricsPassword)
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("receiver answered HTTP %d", resp.StatusCode)
	}
	return nil
}

package kit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// maxBody caps what is read from a provider. Usage answers are a few kilobytes.
const maxBody = 8 << 20

// HTTP calls provider APIs. It never follows a redirect (a redirect would carry the
// Authorization header to another host), and its errors name the method, the path and the
// status only: never the query, the headers or the body.
type HTTP struct {
	client    *http.Client
	userAgent string
}

func newHTTP(base *http.Client, userAgent string) *HTTP {
	c := *base
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	return &HTTP{client: &c, userAgent: userAgent}
}

// StatusError is returned for an answer outside 2xx.
type StatusError struct {
	Method, Path string
	Status       int
	RetryAfter   string
}

func (e *StatusError) Error() string {
	msg := fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.Status)
	if e.RetryAfter != "" {
		msg += " (retry after " + e.RetryAfter + ")"
	}
	return msg
}

// GetJSON GETs rawURL with the given headers and decodes the JSON answer into out.
func (h *HTTP) GetJSON(ctx context.Context, rawURL string, header http.Header, out any) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("bad request URL")
	}
	path := u.Path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("GET %s: cannot build the request", path)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", h.userAgent)
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("GET %s: %v", path, ctx.Err())
		}
		return fmt.Errorf("GET %s: request failed", path)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return &StatusError{Method: http.MethodGet, Path: path, Status: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return fmt.Errorf("GET %s: reading the answer failed", path)
	}
	if len(body) > maxBody {
		return fmt.Errorf("GET %s: answer larger than %d bytes", path, maxBody)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("GET %s: the answer is not the expected JSON", path)
	}
	return nil
}

// ParseTime reads an RFC 3339 time, with or without fractional seconds. "" gives the zero time.
func ParseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad time %q", s)
	}
	return t, nil
}

// MonthStart returns midnight UTC of the first day of t's month (in UTC).
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

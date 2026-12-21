package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ForProtect returns a copy of the client that targets the Protect
// integration API (/proxy/protect/integration).
func (c *Client) ForProtect() *Client {
	cp := *c
	cp.protect = true
	return &cp
}

// Stream opens a long-lived GET (no overall timeout) and calls fn for each
// JSON message received, until ctx is cancelled, the server closes the
// stream, or fn returns an error. The server may send newline-delimited JSON
// or concatenated JSON values; both are handled.
func (c *Client) Stream(ctx context.Context, path string, fn func(json.RawMessage) error) error {
	if c.tlsErr != nil {
		return c.tlsErr
	}
	base := c.baseURL
	if c.protect {
		base = c.hostURL + protectAPIPath
	} else if !c.pathDetected {
		c.detectAPIPath()
		c.pathDetected = true
		base = c.baseURL
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-API-KEY", c.apiKey)
	}
	hc := *c.httpClient
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		return parseAPIError(resp.StatusCode, data)
	}
	return decodeStream(resp.Body, fn)
}

func decodeStream(r io.Reader, fn func(json.RawMessage) error) error {
	dec := json.NewDecoder(bufio.NewReader(r))
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("decoding stream: %w", err)
		}
		if err := fn(raw); err != nil {
			return err
		}
	}
}

// StreamWithReconnect wraps Stream, reconnecting with backoff (max 30s)
// when the connection drops, until ctx is cancelled.
func (c *Client) StreamWithReconnect(ctx context.Context, path string, fn func(json.RawMessage) error, onReconnect func(error)) error {
	delay := time.Second
	for {
		err := c.Stream(ctx, path, fn)
		if ctx.Err() != nil {
			return nil
		}
		if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode < 500 {
			return err // 4xx will not fix itself
		}
		if onReconnect != nil {
			onReconnect(err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		if delay < 30*time.Second {
			delay *= 2
		}
	}
}

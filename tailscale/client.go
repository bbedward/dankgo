// Package tailscale is a minimal client for the tailscaled LocalAPI: plain
// HTTP over the daemon's unix socket.
package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
)

const (
	DefaultSocketPath = "/var/run/tailscale/tailscaled.sock"
	localAPIHost      = "local-tailscaled.sock"
)

// ErrAccessDenied is returned when tailscaled refuses the request to this process.
var ErrAccessDenied = errors.New("access denied")

type Client struct {
	http *http.Client
}

// NewClient talks to the tailscaled socket at socketPath, or DefaultSocketPath when empty.
func NewClient(socketPath string) *Client {
	if socketPath == "" {
		socketPath = DefaultSocketPath
	}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socketPath)
	}
	return &Client{http: &http.Client{Transport: &http.Transport{DialContext: dial}}}
}

func (c *Client) Status(ctx context.Context) (*Status, error) {
	var status Status
	if err := c.GetJSON(ctx, "/localapi/v0/status", &status); err != nil {
		return nil, err
	}
	return &status, nil
}

// WatchIPNBus opens a stream of bus notifications selected by mask.
func (c *Client) WatchIPNBus(ctx context.Context, mask NotifyWatchOpt) (*Watcher, error) {
	path := "/localapi/v0/watch-ipn-bus?mask=" + strconv.FormatUint(uint64(mask), 10)
	res, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return &Watcher{body: res.Body, dec: json.NewDecoder(res.Body)}, nil
}

// GetJSON decodes the response to a GET of a LocalAPI path into v.
func (c *Client) GetJSON(ctx context.Context, path string, v any) error {
	res, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(v)
}

// Send issues a request to a LocalAPI path and discards the response body.
func (c *Client) Send(ctx context.Context, method, path string, body []byte) error {
	res, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+localAPIHost+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: %s", ErrAccessDenied, errorMessage(msg))
	}
	return nil, fmt.Errorf("%s: %s", res.Status, errorMessage(msg))
}

func errorMessage(body []byte) string {
	var j struct{ Error string }
	if err := json.Unmarshal(body, &j); err == nil && j.Error != "" {
		return j.Error
	}
	return strings.TrimSpace(string(body))
}

// Watcher reads notifications from an open IPN bus stream.
type Watcher struct {
	body io.ReadCloser
	dec  *json.Decoder
}

// Next blocks until the next notification arrives or the stream ends.
func (w *Watcher) Next() (Notify, error) {
	var n Notify
	err := w.dec.Decode(&n)
	return n, err
}

func (w *Watcher) Close() error {
	return w.body.Close()
}

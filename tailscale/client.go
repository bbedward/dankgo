// Package tailscale is a minimal client for the tailscaled LocalAPI: plain
// HTTP over the daemon's unix socket, named pipe or the macOS app's loopback port.
package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultSocketPath = "/var/run/tailscale/tailscaled.sock"
	localAPIHost      = "local-tailscaled.sock"
)

// ErrAccessDenied is returned when tailscaled refuses the request to this process.
var ErrAccessDenied = errors.New("access denied")

var errNoLocalAPI = fmt.Errorf("tailscale LocalAPI on %s: %w", runtime.GOOS, errors.ErrUnsupported)

// endpoint is one way to reach the LocalAPI: localAPIHost or a loopback TCP address.
type endpoint struct {
	host  string
	token string
}

type dialFunc func(ctx context.Context) (net.Conn, error)

type Client struct {
	http      *http.Client
	endpoints iter.Seq[endpoint]
}

// NewClient talks to tailscaled over the unix socket at socketPath. When empty
// it finds the local tailscaled for this platform on every request.
func NewClient(socketPath string) *Client {
	if socketPath != "" {
		return newClient(dialUnix(socketPath), localEndpoint)
	}
	return newClient(platformLocalAPI())
}

func newClient(dialLocal dialFunc, endpoints iter.Seq[endpoint]) *Client {
	dial := func(ctx context.Context, _, addr string) (net.Conn, error) {
		if addr == localAPIHost+":80" {
			return dialLocal(ctx)
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
	return &Client{
		http: &http.Client{
			Transport:     &http.Transport{DialContext: dial, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		endpoints: endpoints,
	}
}

func dialUnix(path string) dialFunc {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
}

func localEndpoint(yield func(endpoint) bool) {
	yield(endpoint{host: localAPIHost})
}

func noEndpoints(func(endpoint) bool) {}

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

// Send issues a request to a LocalAPI path, ignoring the response body.
func (c *Client) Send(ctx context.Context, method, path string, body []byte) error {
	res, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// do tries each endpoint in order, moving on only when one cannot be dialed.
func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("tailscale LocalAPI path %q is not absolute", path)
	}
	var dialErrs []error
	for ep := range c.endpoints {
		res, err := c.send(ctx, ep, method, path, body)
		if !isDialError(err) || ctx.Err() != nil {
			return res, err
		}
		dialErrs = append(dialErrs, err)
	}
	if len(dialErrs) == 0 {
		return nil, errNoLocalAPI
	}
	return nil, errors.Join(dialErrs...)
}

func (c *Client) send(ctx context.Context, ep endpoint, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+ep.host+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Host = localAPIHost
	if ep.token != "" {
		req.SetBasicAuth("", ep.token)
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
	return nil, statusError(res, errorMessage(msg, ep.token))
}

func statusError(res *http.Response, msg string) error {
	var err error
	switch res.StatusCode {
	case http.StatusForbidden:
		err = ErrAccessDenied
	default:
		err = errors.New(res.Status)
	}
	if msg == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, msg)
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// errorMessage extracts the error text from a response body, with token redacted.
func errorMessage(body []byte, token string) string {
	msg := strings.TrimSpace(string(body))
	var j struct{ Error string }
	if err := json.Unmarshal(body, &j); err == nil && j.Error != "" {
		msg = j.Error
	}
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "[redacted]")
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

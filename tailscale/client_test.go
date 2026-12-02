package tailscale

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeLocalAPI(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "tailscaled.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	srv := &http.Server{Handler: handler}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return NewClient(sock)
}

const statusJSON = `{
  "Version": "1.104.1",
  "BackendState": "Running",
  "TailscaleIPs": ["100.85.254.40"],
  "CurrentTailnet": {"Name": "user@example.com", "MagicDNSSuffix": "example.ts.net", "MagicDNSEnabled": true},
  "Self": {
    "ID": "nSelf", "NodeID": 1, "HostName": "desk", "DNSName": "desk.example.ts.net.", "OS": "linux",
    "UserID": 12345, "TailscaleIPs": ["100.85.254.40", "fd7a:115c:a1e0::1"], "Online": true
  },
  "Peer": {
    "nodekey:0000000000000000000000000000000000000000000000000000000000000001": {
      "ID": "nPhone", "NodeID": 2, "PublicKey": "nodekey:01", "HostName": "Pixel", "DNSName": "pixel.example.ts.net.",
      "OS": "android", "UserID": 12345, "TailscaleIPs": ["100.97.21.17"], "Tags": ["tag:phone"],
      "Relay": "fra", "LastSeen": "2026-03-01T12:00:00Z", "Online": false, "ExitNodeOption": true,
      "CapMap": {"some-cap": null}, "TaildropTarget": 3
    }
  },
  "User": {"12345": {"ID": 12345, "LoginName": "user@example.com", "DisplayName": "User"}}
}`

func TestStatus(t *testing.T) {
	c := fakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/localapi/v0/status" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, statusJSON)
	})

	s, err := c.Status(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Running", s.BackendState)
	assert.Equal(t, "1.104.1", s.Version)
	require.NotNil(t, s.CurrentTailnet)
	assert.Equal(t, "example.ts.net", s.CurrentTailnet.MagicDNSSuffix)

	require.NotNil(t, s.Self)
	assert.Equal(t, NodeID(1), s.Self.NodeID)
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("100.85.254.40"), netip.MustParseAddr("fd7a:115c:a1e0::1")}, s.Self.TailscaleIPs)

	require.Len(t, s.Peer, 1)
	for _, p := range s.Peer {
		assert.Equal(t, PeerStatus{
			ID: "nPhone", NodeID: 2, HostName: "Pixel", DNSName: "pixel.example.ts.net.", OS: "android",
			UserID: 12345, TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.97.21.17")}, Tags: []string{"tag:phone"},
			Relay: "fra", LastSeen: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), ExitNodeOption: true,
		}, *p)
	}
	assert.Equal(t, map[UserID]UserProfile{12345: {ID: 12345, LoginName: "user@example.com"}}, s.User)
}

func TestWatchIPNBus(t *testing.T) {
	stream := `{"Version":"1.104.1","SessionID":"s1","State":2,"BrowseToURL":"https://login.example/a"}
{"LoginFinished":{}}
{"PeersChanged":[{"ID":3,"StableID":"nLaptop","Name":"laptop.example.ts.net.","User":12345,"Addresses":["100.64.0.3/32"],"Hostinfo":{"Hostname":"laptop","OS":"linux","OSVersion":"6.1"},"Online":true}],"PeersRemoved":[2]}
{"PeerChangedPatch":[{"NodeID":3,"Online":false,"LastSeen":"2026-03-01T12:00:00Z","DERPRegion":4}]}
`
	queries := make(chan string, 1)
	c := fakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/localapi/v0/watch-ipn-bus" {
			http.NotFound(w, r)
			return
		}
		queries <- r.URL.RawQuery
		io.WriteString(w, stream)
	})

	w, err := c.WatchIPNBus(context.Background(), NotifyInitialState|NotifyPeerPatches)
	require.NoError(t, err)
	defer w.Close()
	assert.Equal(t, "mask=32770", <-queries)

	n, err := w.Next()
	require.NoError(t, err)
	require.NotNil(t, n.State)
	assert.Equal(t, StateNeedsLogin, *n.State)
	require.NotNil(t, n.BrowseToURL)
	assert.Equal(t, "https://login.example/a", *n.BrowseToURL)
	assert.Nil(t, n.LoginFinished)

	n, err = w.Next()
	require.NoError(t, err)
	assert.NotNil(t, n.LoginFinished)
	assert.Nil(t, n.State)

	n, err = w.Next()
	require.NoError(t, err)
	online := true
	assert.Equal(t, []*Node{{
		ID: 3, StableID: "nLaptop", Name: "laptop.example.ts.net.", User: 12345,
		Addresses: []netip.Prefix{netip.MustParsePrefix("100.64.0.3/32")},
		Hostinfo:  Hostinfo{Hostname: "laptop", OS: "linux"}, Online: &online,
	}}, n.PeersChanged)
	assert.Equal(t, []NodeID{2}, n.PeersRemoved)

	n, err = w.Next()
	require.NoError(t, err)
	require.Len(t, n.PeerChangedPatch, 1)
	patch := n.PeerChangedPatch[0]
	assert.Equal(t, NodeID(3), patch.NodeID)
	require.NotNil(t, patch.Online)
	assert.False(t, *patch.Online)
	require.NotNil(t, patch.LastSeen)
	assert.True(t, patch.LastSeen.Equal(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)))

	_, err = w.Next()
	assert.ErrorIs(t, err, io.EOF)
}

func TestRequestErrors(t *testing.T) {
	c := fakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/localapi/v0/denied":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "this user is not an operator\n")
		case "/localapi/v0/bad":
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid exit node"}`)
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()

	err := c.Send(ctx, http.MethodPost, "/localapi/v0/denied", nil)
	require.ErrorIs(t, err, ErrAccessDenied)
	assert.Contains(t, err.Error(), "this user is not an operator")

	err = c.GetJSON(ctx, "/localapi/v0/bad", new(struct{}))
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrAccessDenied))
	assert.Equal(t, "400 Bad Request: invalid exit node", err.Error())

	_, err = c.WatchIPNBus(ctx, NotifyInitialState)
	assert.Error(t, err)
}

func TestSend(t *testing.T) {
	type call struct{ method, uri, body string }
	calls := make(chan call, 1)
	c := fakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls <- call{r.Method, r.URL.RequestURI(), string(body)}
	})

	require.NoError(t, c.Send(context.Background(), http.MethodPatch, "/localapi/v0/prefs", []byte(`{"RouteAllSet":true}`)))
	assert.Equal(t, call{"PATCH", "/localapi/v0/prefs", `{"RouteAllSet":true}`}, <-calls)
}

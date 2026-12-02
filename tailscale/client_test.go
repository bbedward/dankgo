package tailscale

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeSocket(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "tailscaled.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	srv := &http.Server{Handler: handler}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func fakeLocalAPI(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	return NewClient(fakeSocket(t, handler))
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
		case "/localapi/v0/empty":
			w.WriteHeader(http.StatusInternalServerError)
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

	err = c.Send(ctx, http.MethodGet, "/localapi/v0/empty", nil)
	assert.EqualError(t, err, "500 Internal Server Error")

	_, err = c.WatchIPNBus(ctx, NotifyInitialState)
	assert.Error(t, err)

	for _, path := range []string{"localapi/v0/status", "@evil.example/localapi/v0/status", "http://evil.example/x", ""} {
		assert.ErrorContains(t, c.Send(ctx, http.MethodGet, path, nil), "not absolute", path)
	}
}

func TestWatchUnblocks(t *testing.T) {
	sock := fakeSocket(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"State":6}`+"\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	nextReturns := func(t *testing.T, w *Watcher, stop func()) {
		t.Helper()
		_, err := w.Next()
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() {
			_, err := w.Next()
			done <- err
		}()
		stop()
		select {
		case err := <-done:
			assert.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("Next did not return")
		}
	}

	t.Run("context cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w, err := NewClient(sock).WatchIPNBus(ctx, NotifyInitialState)
		require.NoError(t, err)
		defer w.Close()
		nextReturns(t, w, cancel)
	})
	t.Run("watcher closed", func(t *testing.T) {
		w, err := NewClient(sock).WatchIPNBus(context.Background(), NotifyInitialState)
		require.NoError(t, err)
		nextReturns(t, w, func() { w.Close() })
	})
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

func TestTokenSentAsBasicAuth(t *testing.T) {
	type seen struct {
		host, user, pass string
		ok               bool
	}
	got := make(chan seen, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		got <- seen{r.Host, user, pass, ok}
		io.WriteString(w, statusJSON)
	}))
	t.Cleanup(srv.Close)

	ep := endpoint{host: srv.Listener.Addr().String(), token: "2ae2ec9e0aa2005784f1"}
	c := newClient(nil, func(yield func(endpoint) bool) { yield(ep) })
	_, err := c.Status(context.Background())
	require.NoError(t, err)
	assert.Equal(t, seen{localAPIHost, "", "2ae2ec9e0aa2005784f1", true}, <-got)
}

func TestUndialableEndpointFallsThrough(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closedPort := ln.Addr().String()
	ln.Close()

	sock := fakeSocket(t, func(w http.ResponseWriter, r *http.Request) {
		_, _, hasAuth := r.BasicAuth()
		assert.False(t, hasAuth)
		io.WriteString(w, statusJSON)
	})
	c := newClient(dialUnix(sock), func(yield func(endpoint) bool) {
		_ = yield(endpoint{host: closedPort, token: "stale"}) && yield(endpoint{host: localAPIHost})
	})

	s, err := c.Status(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Running", s.BackendState)
}

func TestAccessDeniedStopsFallthrough(t *testing.T) {
	const token = "2ae2ec9e0aa2005784f1"
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "bad token "+pass)
	}))
	t.Cleanup(first.Close)
	secondHit := make(chan struct{}, 1)
	second := fakeSocket(t, func(w http.ResponseWriter, r *http.Request) {
		secondHit <- struct{}{}
		io.WriteString(w, statusJSON)
	})
	c := newClient(dialUnix(second), func(yield func(endpoint) bool) {
		_ = yield(endpoint{host: first.Listener.Addr().String(), token: token}) && yield(endpoint{host: localAPIHost})
	})

	_, err := c.Status(context.Background())
	require.ErrorIs(t, err, ErrAccessDenied)
	assert.NotContains(t, err.Error(), token)
	assert.Empty(t, secondHit)
}

func TestAllEndpointsUndialable(t *testing.T) {
	var addrs []string
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addrs = append(addrs, ln.Addr().String())
		ln.Close()
	}
	c := newClient(nil, func(yield func(endpoint) bool) {
		_ = yield(endpoint{host: addrs[0], token: "tok-a"}) && yield(endpoint{host: addrs[1], token: "tok-b"})
	})

	_, err := c.Status(context.Background())
	require.Error(t, err)
	for _, addr := range addrs {
		assert.Contains(t, err.Error(), addr)
	}
	assert.NotContains(t, err.Error(), "tok-")
}

func TestRedirectRefused(t *testing.T) {
	elsewhere := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere <- struct{}{}
	}))
	t.Cleanup(target.Close)
	c := fakeLocalAPI(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/x", http.StatusFound)
	})

	err := c.Send(context.Background(), http.MethodGet, "/localapi/v0/status", nil)
	assert.ErrorContains(t, err, "302 Found")
	assert.Empty(t, elsewhere)
}

func TestNoEndpoints(t *testing.T) {
	c := newClient(nil, noEndpoints)
	_, err := c.Status(context.Background())
	assert.ErrorIs(t, err, errors.ErrUnsupported)
}

func TestMacEndpoints(t *testing.T) {
	type file struct{ path, content string }
	local := endpoint{host: localAPIHost}
	macsys := endpoint{host: "127.0.0.1:51234", token: "9f3c2b1a0d"}
	appStore := endpoint{host: "127.0.0.1:61577", token: "2ae2ec9e0aa2005784f1"}
	macsysFiles := []file{{"Library/Tailscale/sameuserproof-51234", "9f3c2b1a0d\n"}}
	appStoreFile := file{"Containers/W5364U7YZB.io.tailscale.ipn.macos/sameuserproof-61577-2ae2ec9e0aa2005784f1", ""}

	tests := []struct {
		name    string
		ipnport string
		files   []file
		want    []endpoint
	}{
		{name: "nothing installed", want: []endpoint{local}},
		{name: "standalone app", ipnport: "51234", files: macsysFiles, want: []endpoint{macsys, local}},
		{name: "standalone token unreadable", ipnport: "51234", want: []endpoint{local}},
		{name: "standalone empty token", ipnport: "51234", files: []file{{"Library/Tailscale/sameuserproof-51234", "\n"}}, want: []endpoint{local}},
		{name: "standalone bad port", ipnport: "0", files: []file{{"Library/Tailscale/sameuserproof-0", "x"}}, want: []endpoint{local}},
		{name: "app store", files: []file{appStoreFile}, want: []endpoint{local, appStore}},
		{name: "both apps", ipnport: "51234", files: append([]file{appStoreFile}, macsysFiles...), want: []endpoint{macsys, local, appStore}},
		{
			name: "ignores other containers and malformed names",
			files: []file{
				{"Containers/W5364U7YZB.io.tailscale.ipn.macsys/sameuserproof-1000-aaaa", ""},
				{"Containers/W5364U7YZB.io.tailscale.ipn.macos/sameuserproof-1001", ""},
				{"Containers/W5364U7YZB.io.tailscale.ipn.macos/sameuserproof-x-bbbb", ""},
				{"Containers/W5364U7YZB.io.tailscale.ipn.macos/sameuserproof-70000-cccc", ""},
				{"Containers/W5364U7YZB.io.tailscale.ipn.macos/ipnport-1002-dddd", ""},
			},
			want: []endpoint{local},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			shared := filepath.Join(root, "Library", "Tailscale")
			containers := filepath.Join(root, "Containers")
			require.NoError(t, os.MkdirAll(shared, 0o755))
			require.NoError(t, os.MkdirAll(containers, 0o755))
			if tt.ipnport != "" {
				require.NoError(t, os.Symlink(tt.ipnport, filepath.Join(shared, "ipnport")))
			}
			for _, f := range tt.files {
				p := filepath.Join(root, f.path)
				require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
				require.NoError(t, os.WriteFile(p, []byte(f.content), 0o600))
			}
			assert.Equal(t, tt.want, slices.Collect(macEndpoints(shared, containers)))
		})
	}
}

func TestAppStoreProofsNewestFirst(t *testing.T) {
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != "older" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, statusJSON)
	}))
	t.Cleanup(live.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	stalePort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	livePort := live.Listener.Addr().(*net.TCPAddr).Port

	root := t.TempDir()
	dir := filepath.Join(root, "W5364U7YZB.io.tailscale.ipn.macos")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	now := time.Now()
	for name, age := range map[string]time.Duration{
		fmt.Sprintf("sameuserproof-%d-newer", stalePort): 0,
		fmt.Sprintf("sameuserproof-%d-older", livePort):  time.Hour,
	} {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, nil, 0o600))
		require.NoError(t, os.Chtimes(p, now.Add(-age), now.Add(-age)))
	}
	for _, d := range []string{"io.tailscale.ipn.macos", "W5364U7YZBio.tailscale.ipn.macos", "W5364U7YZB.io.tailscale.ipn.macos.old"} {
		p := filepath.Join(root, d, "sameuserproof-1000-aaaa")
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, nil, 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sameuserproof-1001-bbbb"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(root, "io.tailscale.ipn.macos", "sameuserproof-1000-aaaa"), filepath.Join(dir, "sameuserproof-1002-cccc")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "X.io.tailscale.ipn.macos"), nil, 0o600))

	want := []endpoint{
		{host: loopbackHost(stalePort), token: "newer"},
		{host: loopbackHost(livePort), token: "older"},
	}
	eps := appStoreEndpoints(root)
	assert.Equal(t, want, eps)
	assert.Empty(t, appStoreEndpoints(""))

	c := newClient(nil, slices.Values(eps))
	s, err := c.Status(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Running", s.BackendState)
}

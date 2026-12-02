package tailscale

import (
	"iter"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	sameUserProofPrefix = "sameuserproof-"
	appStoreGroupSuffix = ".io.tailscale.ipn.macos"
)

// macEndpoints yields the standalone app, open-source tailscaled, then the App Store app.
func macEndpoints(sharedDir, groupContainers string) iter.Seq[endpoint] {
	return func(yield func(endpoint) bool) {
		if ep, ok := macsysEndpoint(sharedDir); ok && !yield(ep) {
			return
		}
		if !yield(endpoint{host: localAPIHost}) {
			return
		}
		for _, ep := range appStoreEndpoints(groupContainers) {
			if !yield(ep) {
				return
			}
		}
	}
}

// macsysEndpoint reads the port from the ipnport symlink and the token from sameuserproof-<port>.
func macsysEndpoint(sharedDir string) (endpoint, bool) {
	portStr, err := os.Readlink(filepath.Join(sharedDir, "ipnport"))
	if err != nil {
		return endpoint{}, false
	}
	port, ok := parsePort(portStr)
	if !ok {
		return endpoint{}, false
	}
	b, err := os.ReadFile(filepath.Join(sharedDir, sameUserProofPrefix+portStr))
	if err != nil {
		return endpoint{}, false
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return endpoint{}, false
	}
	return endpoint{host: loopbackHost(port), token: token}, true
}

// appStoreEndpoints lists every sameuserproof-<port>-<token> in the App Store
// app's group containers, newest first.
func appStoreEndpoints(groupContainers string) []endpoint {
	if groupContainers == "" {
		return nil
	}
	containers, err := os.ReadDir(groupContainers)
	if err != nil {
		return nil
	}
	type proof struct {
		ep  endpoint
		mod time.Time
	}
	var proofs []proof
	for _, c := range containers {
		if !c.IsDir() || !strings.HasSuffix(c.Name(), appStoreGroupSuffix) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(groupContainers, c.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if !f.Type().IsRegular() {
				continue
			}
			ep, ok := parseAppStoreProof(f.Name())
			if !ok {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			proofs = append(proofs, proof{ep, info.ModTime()})
		}
	}
	slices.SortStableFunc(proofs, func(a, b proof) int { return b.mod.Compare(a.mod) })
	eps := make([]endpoint, len(proofs))
	for i, p := range proofs {
		eps[i] = p.ep
	}
	return eps
}

func parseAppStoreProof(name string) (endpoint, bool) {
	rest, ok := strings.CutPrefix(name, sameUserProofPrefix)
	if !ok {
		return endpoint{}, false
	}
	portStr, token, ok := strings.Cut(rest, "-")
	if !ok || token == "" {
		return endpoint{}, false
	}
	port, ok := parsePort(portStr)
	if !ok {
		return endpoint{}, false
	}
	return endpoint{host: loopbackHost(port), token: token}, true
}

func parsePort(s string) (int, bool) {
	port, err := strconv.Atoi(s)
	return port, err == nil && port > 0 && port <= 65535
}

func loopbackHost(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

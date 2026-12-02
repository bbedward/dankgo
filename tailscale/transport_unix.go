//go:build unix && !darwin && !android

package tailscale

import "iter"

func platformLocalAPI() (dialFunc, iter.Seq[endpoint]) {
	return dialUnix(DefaultSocketPath), localEndpoint
}

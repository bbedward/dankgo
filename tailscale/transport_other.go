//go:build (!unix && !windows) || android || ios

package tailscale

import (
	"context"
	"iter"
	"net"
)

// platformLocalAPI has nothing to reach: mobile Tailscale apps keep their LocalAPI private.
func platformLocalAPI() (dialFunc, iter.Seq[endpoint]) {
	return func(context.Context) (net.Conn, error) { return nil, errNoLocalAPI }, noEndpoints
}

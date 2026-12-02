//go:build darwin && !ios

package tailscale

import (
	"iter"
	"os"
	"path/filepath"
)

const (
	macSocketPath = "/var/run/tailscaled.socket"
	macSharedDir  = "/Library/Tailscale"
)

func platformLocalAPI() (dialFunc, iter.Seq[endpoint]) {
	var groupContainers string
	if home, err := os.UserHomeDir(); err == nil {
		groupContainers = filepath.Join(home, "Library", "Group Containers")
	}
	return dialUnix(macSocketPath), macEndpoints(macSharedDir, groupContainers)
}

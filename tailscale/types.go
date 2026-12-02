package tailscale

import (
	"net/netip"
	"time"
)

type (
	NodeID int64
	UserID int64
)

// Status is the subset of the LocalAPI status this package decodes.
type Status struct {
	Version        string
	BackendState   string
	CurrentTailnet *TailnetStatus
	Self           *PeerStatus
	Peer           map[string]*PeerStatus // keyed by node public key
	User           map[UserID]UserProfile
}

type TailnetStatus struct {
	Name           string
	MagicDNSSuffix string
}

type PeerStatus struct {
	ID             string // stable node ID
	NodeID         NodeID
	HostName       string // OS hostname, not unique in the tailnet
	DNSName        string // MagicDNS name with a trailing dot
	OS             string
	UserID         UserID
	TailscaleIPs   []netip.Addr
	Tags           []string
	Relay          string // home DERP region
	LastSeen       time.Time
	Online         bool
	ExitNode       bool
	ExitNodeOption bool
}

type UserProfile struct {
	ID        UserID
	LoginName string
}

// State is tailscaled's backend state as sent on the IPN bus.
type State int

const (
	StateNoState State = iota
	StateInUseOtherUser
	StateNeedsLogin
	StateNeedsMachineAuth
	StateStopped
	StateStarting
	StateRunning
)

// NotifyWatchOpt selects what an IPN bus watch receives.
type NotifyWatchOpt uint64

const (
	NotifyInitialState  NotifyWatchOpt = 1 << 1
	NotifyInitialPrefs  NotifyWatchOpt = 1 << 2
	NotifyPeerChanges   NotifyWatchOpt = 1 << 12 // PeersChanged and PeersRemoved
	NotifyInitialStatus NotifyWatchOpt = 1 << 14 // InitialStatus, with peers only alongside a peer bit
	NotifyPeerPatches   NotifyWatchOpt = 1 << 15 // PeerChangedPatch, implies NotifyPeerChanges
)

// Notify is one IPN bus message. Nil and empty fields did not change.
type Notify struct {
	State         *State
	BrowseToURL   *string
	LoginFinished *struct{}
	InitialStatus *Status
	SelfChange    *Node

	PeersChanged     []*Node
	PeersRemoved     []NodeID
	PeerChangedPatch []*PeerChange
}

// Node is a peer as carried in IPN bus peer changes.
type Node struct {
	ID        NodeID
	StableID  string
	Name      string // MagicDNS name with a trailing dot
	User      UserID
	Addresses []netip.Prefix
	Hostinfo  Hostinfo
	Tags      []string
	Online    *bool
	LastSeen  *time.Time
}

type Hostinfo struct {
	Hostname string
	OS       string
}

// PeerChange patches single fields of a known peer.
type PeerChange struct {
	NodeID   NodeID
	Online   *bool
	LastSeen *time.Time
}

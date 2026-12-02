package tailscale

import (
	"context"
	"errors"
	"iter"
	"net"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const (
	pipeName        = `\\.\pipe\ProtectedPrefix\Administrators\Tailscale\tailscaled`
	pipeBusyRetry   = 10 * time.Millisecond
	pipeBusyTimeout = 5 * time.Second
)

func platformLocalAPI() (dialFunc, iter.Seq[endpoint]) {
	return dialPipe, localEndpoint
}

// dialPipe opens tailscaled's named pipe for overlapped I/O at the identification level.
func dialPipe(ctx context.Context) (net.Conn, error) {
	name, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return nil, pipeDialError(err)
	}
	ctx, cancel := context.WithTimeoutCause(ctx, pipeBusyTimeout, windows.ERROR_PIPE_BUSY)
	defer cancel()
	const flags = windows.FILE_FLAG_OVERLAPPED | windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION
	for {
		if ctx.Err() != nil {
			return nil, pipeDialError(context.Cause(ctx))
		}
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, flags, 0)
		switch {
		case err == nil:
			return pipeConn{os.NewFile(uintptr(h), pipeName)}, nil
		case !errors.Is(err, windows.ERROR_PIPE_BUSY):
			return nil, pipeDialError(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pipeBusyRetry):
		}
	}
}

func pipeDialError(err error) error {
	return &net.OpError{Op: "dial", Net: "pipe", Addr: pipeAddr(pipeName), Err: err}
}

type pipeConn struct{ *os.File }

func (pipeConn) LocalAddr() net.Addr  { return pipeAddr(pipeName) }
func (pipeConn) RemoteAddr() net.Addr { return pipeAddr(pipeName) }

type pipeAddr string

func (pipeAddr) Network() string  { return "pipe" }
func (a pipeAddr) String() string { return string(a) }

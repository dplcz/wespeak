package transport

import (
	"errors"
	"io"
	"log"
	"net"
	"os"
	"sync/atomic"
	"testing"

	"ts3client/protocol"
)

func TestIsFatalWriteError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"closed", net.ErrClosed, false},
		{"generic", errors.New("boom"), false},
		{"transient", &net.OpError{Op: "write", Net: "udp", Err: testTransientErrno()}, false},
	}
	for _, tc := range testRouteErrnos() {
		cases = append(cases, struct {
			name string
			err  error
			want bool
		}{
			name: tc.name,
			err:  &net.OpError{Op: "write", Net: "udp", Err: &os.SyscallError{Syscall: "send", Err: tc.errno}},
			want: true,
		})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isFatalWriteError(tc.err); got != tc.want {
				t.Fatalf("isFatalWriteError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestReportWriteErrorLifecycle(t *testing.T) {
	primaryErrno := testPrimaryFatalErrno()
	fatalErr := &net.OpError{
		Op:  "write",
		Net: "udp",
		Err: &os.SyscallError{Syscall: "send", Err: primaryErrno},
	}

	// 1. Handshake phase (!connected): must NOT fire OnDisconnect.
	var handshakeCalls atomic.Int32
	hc := &Client{
		cfg: Config{
			Logger:       log.New(io.Discard, "", 0),
			OnDisconnect: func(error) { handshakeCalls.Add(1) },
		},
		waiters: make(map[string]chan *protocol.CommandError),
	}
	hc.reportWriteError(fatalErr)
	if handshakeCalls.Load() != 0 {
		t.Fatalf("expected 0 disconnect callbacks before connected, got %d", handshakeCalls.Load())
	}

	// 2. Voluntary disconnect phase (disconnecting=true): must NOT fire OnDisconnect.
	var discCalls atomic.Int32
	dc := &Client{
		connected:     true,
		disconnecting: true,
		cfg: Config{
			Logger:       log.New(io.Discard, "", 0),
			OnDisconnect: func(error) { discCalls.Add(1) },
		},
		waiters: make(map[string]chan *protocol.CommandError),
	}
	dc.reportWriteError(fatalErr)
	if discCalls.Load() != 0 {
		t.Fatalf("expected 0 disconnect callbacks during voluntary disconnect, got %d", discCalls.Load())
	}

	// 3. Connected session: transient error ignored; fatal error fires OnDisconnect exactly once.
	var calls atomic.Int32
	var gotErr atomic.Value
	waitCh := make(chan *protocol.CommandError, 1)
	c := &Client{
		connected: true,
		cfg: Config{
			Logger: log.New(io.Discard, "", 0),
			OnDisconnect: func(err error) {
				calls.Add(1)
				gotErr.Store(err)
			},
		},
		waiters: map[string]chan *protocol.CommandError{"g1": waitCh},
	}

	c.reportWriteError(&net.OpError{Op: "write", Net: "udp", Err: testTransientErrno()})
	if calls.Load() != 0 {
		t.Fatalf("expected transient error to be ignored, got %d callbacks", calls.Load())
	}

	c.reportWriteError(fatalErr)
	c.reportWriteError(fatalErr)
	if calls.Load() != 1 {
		t.Fatalf("expected OnDisconnect exactly once, got %d", calls.Load())
	}
	if err, _ := gotErr.Load().(error); !errors.Is(err, primaryErrno) {
		t.Fatalf("expected wrapped %v error, got %v", primaryErrno, err)
	}
	if _, open := <-waitCh; open {
		t.Fatalf("expected pending waiter channel to be closed on fatal write error")
	}
}

func TestClientLocalAndRemoteIP(t *testing.T) {
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	conn, err := net.DialUDP("udp", nil, srv.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	c := &Client{conn: conn}
	if got := c.LocalIP(); !got.IsValid() || !got.IsLoopback() {
		t.Fatalf("expected valid loopback LocalIP, got %v", got)
	}
	if got := c.RemoteIP(); !got.IsValid() || !got.IsLoopback() {
		t.Fatalf("expected valid loopback RemoteIP, got %v", got)
	}

	empty := &Client{}
	if empty.LocalIP().IsValid() || empty.RemoteIP().IsValid() {
		t.Fatalf("expected invalid IPs for nil conn")
	}
}

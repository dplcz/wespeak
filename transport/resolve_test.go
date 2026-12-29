package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"testing"
	"time"
)

type fakeServerResolver struct {
	srvFn  func(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	ipFn   func(ctx context.Context, host string) ([]net.IPAddr, error)
	portFn func(ctx context.Context, network, service string) (int, error)

	srvCalls  []string
	ipCalls   []string
	portCalls []string
}

func (f *fakeServerResolver) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	f.srvCalls = append(f.srvCalls, fmt.Sprintf("_%s._%s.%s", service, proto, name))
	if f.srvFn == nil {
		return "", nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return f.srvFn(ctx, service, proto, name)
}

func (f *fakeServerResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	f.ipCalls = append(f.ipCalls, host)
	if f.ipFn == nil {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return f.ipFn(ctx, host)
}

func (f *fakeServerResolver) LookupPort(ctx context.Context, network, service string) (int, error) {
	f.portCalls = append(f.portCalls, network+"/"+service)
	if f.portFn == nil {
		return 0, fmt.Errorf("unknown port %s/%s", network, service)
	}
	return f.portFn(ctx, network, service)
}

func TestResolveServerCandidates_SRVOnlyDomain(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	r := &fakeServerResolver{
		srvFn: func(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
			if service != "ts3" || proto != "udp" || name != "voice.example.test" {
				return "", nil, fmt.Errorf("unexpected SRV query %s/%s/%s", service, proto, name)
			}
			return "", []*net.SRV{
				{Target: "node1.example.test.", Port: 3985, Priority: 0, Weight: 5},
			}, nil
		},
		ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
			if host == "node1.example.test" {
				return []net.IPAddr{{IP: net.ParseIP("198.51.100.10").To4()}}, nil
			}
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		},
	}

	for _, input := range []string{"voice.example.test", "voice.example.test.", "  voice.example.test  "} {
		r.srvCalls = nil
		r.ipCalls = nil
		cands, err := resolveServerCandidates(context.Background(), input, r, logger)
		if err != nil {
			t.Fatalf("resolve(%q): unexpected error: %v", input, err)
		}
		if len(cands) != 1 {
			t.Fatalf("resolve(%q): got %d candidates, want 1", input, len(cands))
		}
		if got := cands[0].udpAddr.String(); got != "198.51.100.10:3985" {
			t.Fatalf("resolve(%q): got addr %s, want 198.51.100.10:3985", input, got)
		}
		if cands[0].target != "node1.example.test:3985" {
			t.Fatalf("resolve(%q): got target %q, want %q", input, cands[0].target, "node1.example.test:3985")
		}
		if len(r.srvCalls) != 1 || r.srvCalls[0] != "_ts3._udp.voice.example.test" {
			t.Fatalf("resolve(%q): srvCalls = %v, want [_ts3._udp.voice.example.test]", input, r.srvCalls)
		}
	}
	if !strings.Contains(logBuf.String(), "[dns] SRV _ts3._udp.voice.example.test -> node1.example.test:3985") {
		t.Fatalf("expected SRV debug log, got: %s", logBuf.String())
	}
}

func TestResolveServerCandidates_SkipsSRVForExplicitPortAndIPs(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantAddr string
		wantIP   []string
		portFn   func(context.Context, string, string) (int, error)
	}{
		{
			name:     "hostname explicit custom port",
			input:    "voice.example.test:3985",
			wantAddr: "198.51.100.1:3985",
			wantIP:   []string{"voice.example.test"},
		},
		{
			name:     "hostname explicit default port",
			input:    "voice.example.test:9987",
			wantAddr: "198.51.100.1:9987",
			wantIP:   []string{"voice.example.test"},
		},
		{
			name:     "ipv4 without port",
			input:    "192.0.2.5",
			wantAddr: "192.0.2.5:9987",
		},
		{
			name:     "ipv4 with port",
			input:    "192.0.2.5:12345",
			wantAddr: "192.0.2.5:12345",
		},
		{
			name:     "ipv6 bare without port",
			input:    "::1",
			wantAddr: "[::1]:9987",
		},
		{
			name:     "ipv6 bare with zone",
			input:    "fe80::1%eth0",
			wantAddr: "[fe80::1%eth0]:9987",
		},
		{
			name:     "ipv6 bracketed without port",
			input:    "[::1]",
			wantAddr: "[::1]:9987",
		},
		{
			name:     "ipv6 bracketed with port",
			input:    "[2001:db8::1]:9999",
			wantAddr: "[2001:db8::1]:9999",
		},
		{
			name:     "service name port",
			input:    "voice.example.test:ts3",
			wantAddr: "198.51.100.1:4567",
			wantIP:   []string{"voice.example.test"},
			portFn: func(_ context.Context, network, service string) (int, error) {
				if network == "udp" && service == "ts3" {
					return 4567, nil
				}
				return 0, fmt.Errorf("unexpected %s/%s", network, service)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeServerResolver{
				ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.ParseIP("198.51.100.1").To4()}}, nil
				},
				portFn: tc.portFn,
			}
			cands, err := resolveServerCandidates(context.Background(), tc.input, r, nil)
			if err != nil {
				t.Fatalf("resolve(%q): %v", tc.input, err)
			}
			if len(r.srvCalls) != 0 {
				t.Fatalf("resolve(%q): expected no SRV calls, got %v", tc.input, r.srvCalls)
			}
			if len(cands) != 1 || cands[0].udpAddr.String() != tc.wantAddr {
				t.Fatalf("resolve(%q): got %+v, want %s", tc.input, cands, tc.wantAddr)
			}
			if len(r.ipCalls) != len(tc.wantIP) {
				t.Fatalf("resolve(%q): ipCalls=%v, want %v", tc.input, r.ipCalls, tc.wantIP)
			}
		})
	}
}

func TestResolveServerCandidates_MalformedInputs(t *testing.T) {
	inputs := []string{"", "   ", ":9987", "[::1]:", "[]", "bad:addr:here", "host:0", "host:70000"}
	for _, input := range inputs {
		r := &fakeServerResolver{}
		if _, err := resolveServerCandidates(context.Background(), input, r, nil); err == nil {
			t.Fatalf("resolve(%q): expected error, got nil", input)
		}
		if len(r.srvCalls) != 0 {
			t.Fatalf("resolve(%q): expected no SRV calls, got %v", input, r.srvCalls)
		}
	}
}

func TestResolveServerCandidates_FallbackCases(t *testing.T) {
	t.Run("not found falls back silently", func(t *testing.T) {
		var logBuf bytes.Buffer
		r := &fakeServerResolver{
			ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("198.51.100.20").To4()}}, nil
			},
		}
		cands, err := resolveServerCandidates(context.Background(), "plain.example.test", r, log.New(&logBuf, "", 0))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := cands[0].udpAddr.String(); got != "198.51.100.20:9987" {
			t.Fatalf("got %s, want 198.51.100.20:9987", got)
		}
		if logBuf.Len() != 0 {
			t.Fatalf("expected silent fallback on NXDOMAIN, got log: %s", logBuf.String())
		}
	})

	t.Run("transient SRV error logs and falls back", func(t *testing.T) {
		var logBuf bytes.Buffer
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, name string) (string, []*net.SRV, error) {
				return "", nil, &net.DNSError{Err: "server misbehaving", Name: name}
			},
			ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("198.51.100.21").To4()}}, nil
			},
		}
		cands, err := resolveServerCandidates(context.Background(), "plain.example.test", r, log.New(&logBuf, "", 0))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := cands[0].udpAddr.String(); got != "198.51.100.21:9987" {
			t.Fatalf("got %s, want 198.51.100.21:9987", got)
		}
		if !strings.Contains(logBuf.String(), "falling back") {
			t.Fatalf("expected fallback log, got: %s", logBuf.String())
		}
	})

	t.Run("unusable SRV records fall back", func(t *testing.T) {
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{
					{Target: ".", Port: 0, Priority: 0, Weight: 0},
					{Target: "", Port: 3985, Priority: 1, Weight: 1},
					{Target: "zero-port.example.test.", Port: 0, Priority: 2, Weight: 1},
				}, nil
			},
			ipFn: func(_ context.Context, _ string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("198.51.100.22").To4()}}, nil
			},
		}
		cands, err := resolveServerCandidates(context.Background(), "plain.example.test", r, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := cands[0].udpAddr.String(); got != "198.51.100.22:9987" {
			t.Fatalf("got %s, want 198.51.100.22:9987", got)
		}
	})

	t.Run("skips unresolvable SRV target and deduplicates", func(t *testing.T) {
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{
					{Target: "dead.example.test.", Port: 3985, Priority: 0, Weight: 10},
					{Target: "live1.example.test.", Port: 3986, Priority: 10, Weight: 10},
					{Target: "live2.example.test.", Port: 3986, Priority: 20, Weight: 10},
				}, nil
			},
			ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
				if host == "live1.example.test" || host == "live2.example.test" {
					return []net.IPAddr{
						{IP: net.ParseIP("198.51.100.30").To4()},
						{IP: net.ParseIP("198.51.100.31").To4()},
					}, nil
				}
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			},
		}
		cands, err := resolveServerCandidates(context.Background(), "multi.example.test", r, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(cands) != 2 {
			t.Fatalf("got %d candidates (%+v), want 2 deduplicated", len(cands), cands)
		}
		if cands[0].udpAddr.String() != "198.51.100.30:3986" || cands[1].udpAddr.String() != "198.51.100.31:3986" {
			t.Fatalf("unexpected candidates: %+v", cands)
		}
	})

	t.Run("all SRV targets fail and direct fails preserves SRV error", func(t *testing.T) {
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{
					{Target: "dangling.example.test.", Port: 3985, Priority: 0, Weight: 5},
				}, nil
			},
		}
		_, err := resolveServerCandidates(context.Background(), "broken.example.test", r, nil)
		if err == nil || !strings.Contains(err.Error(), "via SRV") || !strings.Contains(err.Error(), "dangling.example.test:3985") {
			t.Fatalf("expected SRV diagnostic error, got: %v", err)
		}
	})

	t.Run("all SRV targets fail falls back when direct exists", func(t *testing.T) {
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, _ string) (string, []*net.SRV, error) {
				return "", []*net.SRV{
					{Target: "dangling.example.test.", Port: 3985, Priority: 0, Weight: 5},
				}, nil
			},
			ipFn: func(_ context.Context, host string) ([]net.IPAddr, error) {
				if host == "fallback.example.test" {
					return []net.IPAddr{{IP: net.ParseIP("198.51.100.40").To4()}}, nil
				}
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			},
		}
		cands, err := resolveServerCandidates(context.Background(), "fallback.example.test", r, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := cands[0].udpAddr.String(); got != "198.51.100.40:9987" {
			t.Fatalf("got %s, want 198.51.100.40:9987", got)
		}
	})

	t.Run("canceled context stops without fallback", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		r := &fakeServerResolver{
			srvFn: func(_ context.Context, _, _, _ string) (string, []*net.SRV, error) {
				cancel()
				return "", nil, context.Canceled
			},
		}
		_, err := resolveServerCandidates(ctx, "voice.example.test", r, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		if len(r.ipCalls) != 0 {
			t.Fatalf("expected no IP fallback calls after cancel, got %v", r.ipCalls)
		}
	})
}

func TestOrderSRVRecords_RFC2782(t *testing.T) {
	recs := []*net.SRV{
		nil,
		{Target: ".", Port: 0, Priority: 0, Weight: 1},
		{Target: "", Port: 9987, Priority: 0, Weight: 1},
		{Target: "low.example.test.", Port: 9987, Priority: 20, Weight: 1},
		{Target: "w10.example.test.", Port: 3985, Priority: 5, Weight: 10},
		{Target: "w0.example.test.", Port: 3985, Priority: 5, Weight: 0},
		{Target: "w20.example.test.", Port: 3985, Priority: 5, Weight: 20},
		{Target: "high.example.test.", Port: 3984, Priority: 1, Weight: 5},
	}

	// Roll sequence: 0 picks w0 (weight 0 placed first per RFC 2782), then 15 picks w20 (sum 30, running w10=10 < 15 <= w20=30).
	rolls := []int64{0, 15}
	idx := 0
	ordered := orderSRVRecords(recs, func(n int64) int64 {
		v := rolls[idx]
		idx++
		return v % n
	})

	want := []string{"high.example.test.", "w0.example.test.", "w20.example.test.", "w10.example.test.", "low.example.test."}
	if len(ordered) != len(want) {
		t.Fatalf("len=%d, want %d", len(ordered), len(want))
	}
	for i, w := range want {
		if ordered[i].Target != w {
			t.Fatalf("ordered[%d]=%q, want %q", i, ordered[i].Target, w)
		}
	}

	// All zero weights should still terminate cleanly and return all records.
	zeros := []*net.SRV{
		{Target: "a.example.test.", Port: 9987, Priority: 0, Weight: 0},
		{Target: "b.example.test.", Port: 9987, Priority: 0, Weight: 0},
	}
	orderedZeros := orderSRVRecords(zeros, func(n int64) int64 { return n - 1 })
	if len(orderedZeros) != 2 || orderedZeros[0].Target != "b.example.test." || orderedZeros[1].Target != "a.example.test." {
		t.Fatalf("unexpected zero-weight ordering: %+v", orderedZeros)
	}
}

func TestCandidateFailoverHelpers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Single candidate reuses parent context directly.
	singleCtx, singleCancel := candidateAttemptContext(ctx, 1)
	defer singleCancel()
	if singleCtx != ctx {
		t.Fatalf("expected single candidate to reuse parent context")
	}

	// Two candidates get roughly half the remaining deadline.
	twoCtx, twoCancel := candidateAttemptContext(ctx, 2)
	defer twoCancel()
	twoDeadline, ok := twoCtx.Deadline()
	if !ok {
		t.Fatalf("expected deadline on multi-candidate context")
	}
	rem := time.Until(twoDeadline)
	if rem < 4*time.Second || rem > 6*time.Second {
		t.Fatalf("expected ~5s budget, got %s", rem)
	}

	i1Err := init1Error{err: context.DeadlineExceeded}
	if !errors.Is(i1Err, context.DeadlineExceeded) {
		t.Fatalf("expected init1Error to unwrap context.DeadlineExceeded")
	}
	if got := i1Err.Error(); got != "handshake Init0->Init1: context deadline exceeded" {
		t.Fatalf("unexpected init1Error text: %q", got)
	}
	if !shouldRetryNextCandidate(ctx, i1Err) {
		t.Fatalf("expected retry on init1Error while parent ctx active")
	}
	if shouldRetryNextCandidate(ctx, ErrCustomLicenseRootRejected) {
		t.Fatalf("must not retry on ErrCustomLicenseRootRejected")
	}
	cancel()
	if shouldRetryNextCandidate(ctx, i1Err) {
		t.Fatalf("must not retry after parent ctx canceled")
	}
}

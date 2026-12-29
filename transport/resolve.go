package transport

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTS3Port      = "9987"
	minCandidateAttempt = 2 * time.Second
)

type serverResolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (cname string, addrs []*net.SRV, err error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupPort(ctx context.Context, network, service string) (port int, err error)
}

type netServerResolver struct {
	r *net.Resolver
}

func (n netServerResolver) LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
	return n.r.LookupSRV(ctx, service, proto, name)
}

func (n netServerResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return n.r.LookupIPAddr(ctx, host)
}

func (n netServerResolver) LookupPort(ctx context.Context, network, service string) (int, error) {
	return n.r.LookupPort(ctx, network, service)
}

type resolvedCandidate struct {
	target  string
	udpAddr *net.UDPAddr
}

// init1Error marks a failure during the initial Init0->Init1 exchange before any
// server response is accepted, so multi-candidate SRV/DNS dials can fail over safely.
type init1Error struct{ err error }

func (e init1Error) Error() string { return "handshake Init0->Init1: " + e.err.Error() }
func (e init1Error) Unwrap() error { return e.err }

func parseDialTarget(raw string) (host, port string, trySRV bool, err error) {
	if h, p, serr := net.SplitHostPort(raw); serr == nil {
		h = strings.TrimSpace(h)
		p = strings.TrimSpace(p)
		if h == "" {
			return "", "", false, errors.New("empty host")
		}
		if p == "" {
			return "", "", false, errors.New("empty port")
		}
		return h, p, false, nil
	}

	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		h := strings.TrimSpace(raw[1 : len(raw)-1])
		if h == "" {
			return "", "", false, errors.New("empty IPv6 host")
		}
		return h, defaultTS3Port, false, nil
	}

	// Bare IPv4 or IPv6 literal (with or without zone ID).
	if _, perr := netip.ParseAddr(raw); perr == nil {
		return raw, defaultTS3Port, false, nil
	}

	if strings.Contains(raw, ":") {
		return "", "", false, errors.New("invalid host:port")
	}

	// Plain hostname without explicit port.
	return raw, defaultTS3Port, true, nil
}

func resolveServerCandidates(ctx context.Context, rawAddr string, resolver serverResolver, logger *log.Logger) ([]resolvedCandidate, error) {
	addr := strings.TrimSpace(rawAddr)
	if addr == "" {
		return nil, fmt.Errorf("ts3: resolve %q: empty address", rawAddr)
	}

	host, portStr, trySRV, err := parseDialTarget(addr)
	if err != nil {
		return nil, fmt.Errorf("ts3: resolve %q: %w", addr, err)
	}

	portNum, err := parseUDPPort(ctx, resolver, portStr)
	if err != nil {
		return nil, fmt.Errorf("ts3: resolve %q: %w", addr, err)
	}

	if !trySRV {
		cands, err := resolveHostPortCandidates(ctx, resolver, host, portNum)
		if err != nil {
			return nil, fmt.Errorf("ts3: resolve %q: %w", addr, err)
		}
		return cands, nil
	}

	srvHost := strings.TrimSuffix(host, ".")
	if srvHost != "" {
		_, records, srvErr := resolver.LookupSRV(ctx, "ts3", "udp", srvHost)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("ts3: resolve %q: %w", addr, ctx.Err())
		}
		if srvErr == nil {
			ordered := orderSRVRecords(records, rand.Int64N)
			if len(ordered) > 0 {
				var (
					cands          []resolvedCandidate
					seen           = make(map[netip.AddrPort]struct{})
					firstTargetErr error
				)
				for _, rec := range ordered {
					targetHost := strings.TrimSuffix(strings.TrimSpace(rec.Target), ".")
					targetPort := int(rec.Port)
					targetLabel := net.JoinHostPort(targetHost, strconv.Itoa(targetPort))

					targetCands, terr := resolveHostPortCandidates(ctx, resolver, targetHost, targetPort)
					if ctx.Err() != nil {
						return nil, fmt.Errorf("ts3: resolve %q: %w", addr, ctx.Err())
					}
					if terr != nil {
						if firstTargetErr == nil {
							firstTargetErr = fmt.Errorf("SRV target %q: %w", targetLabel, terr)
						}
						if logger != nil {
							logger.Printf("[dns] SRV _ts3._udp.%s -> %s resolve failed: %v", srvHost, targetLabel, terr)
						}
						continue
					}
					if logger != nil {
						logger.Printf("[dns] SRV _ts3._udp.%s -> %s (priority=%d weight=%d, %d addr(s))",
							srvHost, targetLabel, rec.Priority, rec.Weight, len(targetCands))
					}
					for _, c := range targetCands {
						key := c.udpAddr.AddrPort()
						if _, dup := seen[key]; dup {
							continue
						}
						seen[key] = struct{}{}
						cands = append(cands, c)
					}
				}
				if len(cands) > 0 {
					return cands, nil
				}
				// All SRV targets failed to resolve; try direct A/AAAA fallback,
				// but preserve the SRV target error if direct resolution also fails.
				if direct, derr := resolveHostPortCandidates(ctx, resolver, host, portNum); derr == nil {
					if logger != nil {
						logger.Printf("[dns] all SRV targets for %s failed to resolve; falling back to %s",
							srvHost, net.JoinHostPort(host, strconv.Itoa(portNum)))
					}
					return direct, nil
				}
				if ctx.Err() != nil {
					return nil, fmt.Errorf("ts3: resolve %q: %w", addr, ctx.Err())
				}
				return nil, fmt.Errorf("ts3: resolve %q via SRV: %w", addr, firstTargetErr)
			}
		} else if logger != nil {
			var dnsErr *net.DNSError
			if !(errors.As(srvErr, &dnsErr) && dnsErr.IsNotFound) {
				logger.Printf("[dns] SRV _ts3._udp.%s lookup failed (%v), falling back to %s",
					srvHost, srvErr, net.JoinHostPort(host, strconv.Itoa(portNum)))
			}
		}
	}

	directLabel := net.JoinHostPort(host, strconv.Itoa(portNum))
	direct, err := resolveHostPortCandidates(ctx, resolver, host, portNum)
	if err != nil {
		return nil, fmt.Errorf("ts3: resolve %q: %w", directLabel, err)
	}
	return direct, nil
}

func parseUDPPort(ctx context.Context, resolver serverResolver, portStr string) (int, error) {
	if p, err := strconv.Atoi(portStr); err == nil {
		if p < 1 || p > 65535 {
			return 0, fmt.Errorf("invalid port %q", portStr)
		}
		return p, nil
	}
	p, err := resolver.LookupPort(ctx, "udp", portStr)
	if err != nil {
		return 0, err
	}
	if p < 1 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q", portStr)
	}
	return p, nil
}

func resolveHostPortCandidates(ctx context.Context, resolver serverResolver, host string, port int) ([]resolvedCandidate, error) {
	label := net.JoinHostPort(host, strconv.Itoa(port))
	if ip, err := netip.ParseAddr(host); err == nil {
		return []resolvedCandidate{{
			target: label,
			udpAddr: &net.UDPAddr{
				IP:   net.IP(ip.AsSlice()),
				Port: port,
				Zone: ip.Zone(),
			},
		}}, nil
	}

	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}

	cands := make([]resolvedCandidate, 0, len(ips))
	for _, ipa := range ips {
		if len(ipa.IP) == 0 {
			continue
		}
		cands = append(cands, resolvedCandidate{
			target: label,
			udpAddr: &net.UDPAddr{
				IP:   ipa.IP,
				Port: port,
				Zone: ipa.Zone,
			},
		})
	}
	if len(cands) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return cands, nil
}

// orderSRVRecords filters out unusable SRV records and orders the rest per RFC 2782:
// ascending Priority, with weighted random ordering within each Priority group.
func orderSRVRecords(records []*net.SRV, randInt64N func(int64) int64) []*net.SRV {
	valid := make([]*net.SRV, 0, len(records))
	for _, r := range records {
		if r == nil || r.Port == 0 {
			continue
		}
		t := strings.TrimSpace(r.Target)
		if t == "" || t == "." {
			continue
		}
		valid = append(valid, r)
	}
	if len(valid) <= 1 {
		return valid
	}
	if randInt64N == nil {
		randInt64N = rand.Int64N
	}

	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].Priority < valid[j].Priority
	})

	out := make([]*net.SRV, 0, len(valid))
	for start := 0; start < len(valid); {
		end := start + 1
		for end < len(valid) && valid[end].Priority == valid[start].Priority {
			end++
		}
		group := valid[start:end]
		if len(group) == 1 {
			out = append(out, group[0])
		} else {
			out = append(out, shuffleSRVGroup(group, randInt64N)...)
		}
		start = end
	}
	return out
}

func shuffleSRVGroup(group []*net.SRV, randInt64N func(int64) int64) []*net.SRV {
	rem := make([]*net.SRV, len(group))
	copy(rem, group)
	ordered := make([]*net.SRV, 0, len(group))

	for len(rem) > 1 {
		// RFC 2782: place weight-0 entries before positive-weight entries.
		sort.SliceStable(rem, func(i, j int) bool {
			return (rem[i].Weight == 0) && (rem[j].Weight != 0)
		})

		var sum int64
		for _, r := range rem {
			sum += int64(r.Weight)
		}

		chosen := 0
		if sum == 0 {
			chosen = int(randInt64N(int64(len(rem))))
		} else {
			roll := randInt64N(sum + 1)
			var running int64
			for i, r := range rem {
				running += int64(r.Weight)
				if running >= roll {
					chosen = i
					break
				}
			}
		}

		ordered = append(ordered, rem[chosen])
		rem = append(rem[:chosen], rem[chosen+1:]...)
	}
	if len(rem) == 1 {
		ordered = append(ordered, rem[0])
	}
	return ordered
}

func candidateAttemptContext(connCtx context.Context, remainingCandidates int) (context.Context, context.CancelFunc) {
	if remainingCandidates <= 1 {
		return connCtx, func() {}
	}
	deadline, ok := connCtx.Deadline()
	if !ok {
		return connCtx, func() {}
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return connCtx, func() {}
	}
	budget := remaining / time.Duration(remainingCandidates)
	if budget < minCandidateAttempt && remaining > minCandidateAttempt {
		budget = minCandidateAttempt
	}
	return context.WithTimeout(connCtx, budget)
}

func shouldRetryNextCandidate(connCtx context.Context, err error) bool {
	if connCtx.Err() != nil {
		return false
	}
	var i1e init1Error
	return errors.As(err, &i1e)
}

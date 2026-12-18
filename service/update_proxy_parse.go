package service

import (
	"net/url"
	"strings"
)

func parseWindowsProxyServer(raw, targetScheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	// Single proxy endpoint (e.g. "127.0.0.1:7890" or "http://127.0.0.1:7890").
	if !strings.Contains(raw, "=") {
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		return url.Parse(raw)
	}

	// Per-scheme syntax (e.g. "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:7891").
	byScheme := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			byScheme[k] = v
		}
	}

	var picked, prefix string
	switch {
	case strings.EqualFold(targetScheme, "https") && byScheme["https"] != "":
		picked, prefix = byScheme["https"], "http://"
	case byScheme["http"] != "":
		picked, prefix = byScheme["http"], "http://"
	case byScheme["socks"] != "":
		picked, prefix = byScheme["socks"], "socks5://"
	default:
		return nil, nil
	}

	if !strings.Contains(picked, "://") {
		picked = prefix + picked
	}
	return url.Parse(picked)
}

func shouldBypassWindowsProxy(host, override string) bool {
	if host == "" || strings.TrimSpace(override) == "" {
		return false
	}
	host = strings.ToLower(strings.TrimSpace(host))
	for _, rule := range strings.Split(override, ";") {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "" {
			continue
		}
		if rule == "<local>" && !strings.Contains(host, ".") {
			return true
		}
		if rule == host {
			return true
		}
		if strings.HasPrefix(rule, "*") && strings.HasSuffix(host, rule[1:]) {
			return true
		}
		if strings.HasSuffix(rule, "*") && strings.HasPrefix(host, rule[:len(rule)-1]) {
			return true
		}
	}
	return false
}

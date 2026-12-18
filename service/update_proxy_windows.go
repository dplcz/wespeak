//go:build windows

package service

import (
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func resolveUpdateProxy(req *http.Request) (*url.URL, error) {
	// 1. Honor explicit HTTP_PROXY / HTTPS_PROXY / ALL_PROXY environment variables first.
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}

	// 2. Fall back to Windows Internet Settings system proxy (Clash, v2rayN, etc.).
	k, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`,
		registry.QUERY_VALUE,
	)
	if err != nil {
		return nil, nil
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil, nil
	}

	rawServer, _, err := k.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(rawServer) == "" {
		return nil, nil
	}

	override, _, _ := k.GetStringValue("ProxyOverride")
	if req != nil && req.URL != nil && shouldBypassWindowsProxy(req.URL.Hostname(), override) {
		return nil, nil
	}

	scheme := "https"
	if req != nil && req.URL != nil && req.URL.Scheme != "" {
		scheme = req.URL.Scheme
	}
	return parseWindowsProxyServer(rawServer, scheme)
}

//go:build !windows

package service

import (
	"net/http"
	"net/url"
)

func resolveUpdateProxy(req *http.Request) (*url.URL, error) {
	return http.ProxyFromEnvironment(req)
}

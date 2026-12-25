//go:build !android && !ios

package vlan

import (
	"bufio"
	"os"
	"strings"
)

// DefaultLiveEnvKeys lists the environment keys recognized by the Phase 0 live probe and CLI.
var DefaultLiveEnvKeys = []string{
	"TS3_TEST_ADDR",
	"TS3_TEST_PASSWORD",
	"TS3_TEST_CHANNEL",
	"TS3_TEST_CHANNEL_PASSWORD",
	"TS3_TEST_ENCRYPTED_CHANNEL",
	"TS3_TEST_NICK",
	"TS3_TEST_NICK_RX",
}

// LoadEnvFile parses KEY=VALUE lines from path, skipping blank lines and # comments.
func LoadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	vals := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(v)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		vals[key] = val
	}
	return vals, sc.Err()
}

// MergeLiveEnv loads optional envPath (ignoring os.ErrNotExist) and overlays non-empty OS env vars.
func MergeLiveEnv(envPath string) (map[string]string, error) {
	vals := make(map[string]string)
	if envPath != "" {
		loaded, err := LoadEnvFile(envPath)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for k, v := range loaded {
			vals[k] = v
		}
	}
	for _, k := range DefaultLiveEnvKeys {
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	return vals, nil
}

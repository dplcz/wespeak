package service

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// defaultUpdatePublicKeyBase64 embeds the release Ed25519 public key (base64, 32 bytes).
// To rotate signing keys, run `go run ./scripts/release_manifest.go -keygen` and update
// this value alongside the RELEASE_SIGNING_KEY repository secret.
const defaultUpdatePublicKeyBase64 = "5OwUEwjTd/7btArWC0x2zwip/XzdBY7x53Iy/UMzUus="

var errUpdateVerify = errors.New("update verification failed")

type releaseManifest struct {
	Version     string                          `json:"version"`
	PublishedAt string                          `json:"publishedAt"`
	Notes       string                          `json:"notes,omitempty"`
	Assets      map[string]releaseManifestAsset `json:"assets"`
}

type releaseManifestAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func verifyAndParseManifest(rawManifest, rawSig []byte, pubKeyB64 string) (*releaseManifest, error) {
	pubTrim := strings.TrimSpace(pubKeyB64)
	if pubTrim == "" || strings.HasPrefix(pubTrim, "REPLACE_") {
		return nil, fmt.Errorf("%w: embedded signing public key is not configured", errUpdateVerify)
	}
	pubBytes, err := base64.StdEncoding.DecodeString(pubTrim)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid embedded public key", errUpdateVerify)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(rawSig)))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, fmt.Errorf("%w: invalid signature format", errUpdateVerify)
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), rawManifest, sigBytes) {
		return nil, fmt.Errorf("%w: manifest signature mismatch", errUpdateVerify)
	}

	var m releaseManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return nil, fmt.Errorf("%w: parse manifest json: %v", errUpdateVerify, err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return nil, fmt.Errorf("%w: manifest missing version", errUpdateVerify)
	}
	return &m, nil
}

// compareSemver returns 1 if a > b, 0 if equal, -1 if a < b.
// Supports vMAJOR.MINOR.PATCH[-prerelease], ordering stable releases above prereleases.
func compareSemver(a, b string) int {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA && !okB {
		return 0
	}
	if !okA {
		return -1
	}
	if !okB {
		return 1
	}
	if pa.major != pb.major {
		return cmpInt(pa.major, pb.major)
	}
	if pa.minor != pb.minor {
		return cmpInt(pa.minor, pb.minor)
	}
	if pa.patch != pb.patch {
		return cmpInt(pa.patch, pb.patch)
	}
	switch {
	case pa.pre == "" && pb.pre != "":
		return 1
	case pa.pre != "" && pb.pre == "":
		return -1
	default:
		return comparePrerelease(pa.pre, pb.pre)
	}
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := len(ap)
	if len(bp) < n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		if aErr == nil && bErr == nil {
			return cmpInt(ai, bi)
		}
		return strings.Compare(ap[i], bp[i])
	}
	return cmpInt(len(ap), len(bp))
}

type semver struct {
	major, minor, patch int
	pre                 string
}

func parseSemver(s string) (semver, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
	if s == "" || s == "dev" {
		return semver{}, false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat := 0
	var err3 error
	if len(parts) == 3 {
		pat, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semver{}, false
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre}, true
}

func cmpInt(a, b int) int {
	if a > b {
		return 1
	}
	if a < b {
		return -1
	}
	return 0
}

package service

import (
	"context"
	"encoding/base64"
	"strings"
	"unicode"
	"unicode/utf8"

	"ts3client/internal/crypto"
	"ts3client/storage"
)

// A QR is a private identity backup, not a public UID or a URL. Base64 only
// provides an ASCII envelope for scanners with different charset heuristics.
const (
	identityQRPrefix = "WeSpeak:identity:1:"
	maxQRINIBytes    = 768
)

// ScannedIdentity holds a preview. Keep the private INI out of JSON and never
// use the scanned name, code or a decoder's diagnostics in an error.
type ScannedIdentity struct {
	Name string
	UID  string
	ini  string
}

// EncodeIdentityQR produces a bounded payload from an in-memory ExportINI result.
func EncodeIdentityQR(content string) (string, error) {
	if len(content) > maxQRINIBytes {
		return "", invalidArg("identity too large for QR transfer")
	}
	if _, err := previewIdentity([]byte(content)); err != nil {
		return "", err
	}
	return identityQRPrefix + base64.RawStdEncoding.EncodeToString([]byte(content)), nil
}

// ParseIdentityQR accepts only this app's versioned, canonical QR envelope.
// File imports keep their more permissive TS3 compatibility rules.
func ParseIdentityQR(code string) (*ScannedIdentity, error) {
	payload, ok := strings.CutPrefix(code, identityQRPrefix)
	if !ok || len(payload) > base64.RawStdEncoding.EncodedLen(maxQRINIBytes) || strings.ContainsAny(payload, "\r\n") {
		return nil, invalidArg("invalid identity QR")
	}
	data, err := base64.RawStdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return nil, invalidArg("invalid identity QR")
	}
	return previewIdentity(data)
}

func previewIdentity(data []byte) (*ScannedIdentity, error) {
	invalid := invalidArg("invalid identity QR")
	if !utf8.Valid(data) {
		return nil, invalid
	}
	doc, err := storage.ParseTS3IdentityINI(data)
	if err != nil || strings.TrimSpace(doc.Name) == "" {
		return nil, invalid
	}
	// Reject duplicate keys, extra sections, and misleading display metadata.
	canonical, err := storage.FormatTS3IdentityINI(doc)
	if err != nil || string(canonical) != string(data) {
		return nil, invalid
	}
	for _, label := range []string{doc.Name, doc.Nickname, doc.PhoneticNickname} {
		for _, r := range label {
			if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
				return nil, invalid
			}
		}
	}
	id, err := crypto.ImportTS3Identity(doc.IdentityString)
	if err != nil {
		return nil, invalid
	}
	uid, err := id.UID()
	if err != nil {
		return nil, invalid
	}
	return &ScannedIdentity{Name: doc.Name, UID: uid, ini: string(data)}, nil
}

// Import writes only the previewed identity, through normal INI validation and
// name disambiguation. A second scan must not create a duplicate of a local UID.
func (q *ScannedIdentity) Import(ctx context.Context, s *IdentityService) (IdentityDTO, error) {
	if q == nil || q.ini == "" {
		return IdentityDTO{}, invalidArg("missing identity QR")
	}
	if err := ctx.Err(); err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return s.importINI(ImportIdentityINIReq{Content: q.ini}, true)
}

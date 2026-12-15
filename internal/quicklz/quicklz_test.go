package quicklz

import (
	"bytes"
	"strings"
	"testing"
)

func TestQuickLZRoundTrip(t *testing.T) {
	samples := []string{
		"",
		"short",
		"hello world hello world",
		strings.Repeat("channellist cid=1 cpid=0 channel_name=Default\\sChannel channel_codec=4 channel_codec_quality=6|", 20),
		"initserver virtualserver_name=TeamSpeak\\s]I[\\sServer virtualserver_welcomemessage=Welcome\\sto\\sTeamSpeak virtualserver_platform=Linux virtualserver_version=3.13.7\\s[Build:\\s1655727713] virtualserver_maxclients=32 aclid=1 acn=GoTestBot",
		strings.Repeat("AAAAAAAAAAAAAAAAAAAAAAAAAAAAABBBBBBBBBBBBBBBBBBBBBBB", 15),
	}

	for i, s := range samples {
		in := []byte(s)
		comp := Compress(in)
		out, err := Decompress(comp)
		if err != nil {
			t.Fatalf("sample %d: Decompress failed: %v", i, err)
		}
		if !bytes.Equal(out, in) {
			t.Fatalf("sample %d: round-trip mismatch (got len %d, want %d)", i, len(out), len(in))
		}
	}

	// Verify highly repetitive TS3 channellist actually shrinks significantly
	big := []byte(samples[3])
	comp := Compress(big)
	if len(comp) >= len(big)/2 {
		t.Fatalf("expected strong compression on repeated channellist: raw=%d comp=%d", len(big), len(comp))
	}
}

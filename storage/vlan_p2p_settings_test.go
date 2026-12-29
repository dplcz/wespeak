package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVLANP2PSettingsDefaultsLegacyAndValidation(t *testing.T) {
	dir := t.TempDir()
	store := newSettingsStore(filepath.Join(dir, "settings.json"))

	// 1. Default values (no file).
	def, err := store.Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if def.VLAN.P2PEnabled || def.VLAN.P2PAcceptedPrivacyRisk {
		t.Fatalf("P2P must default off: %+v", def.VLAN)
	}
	if !def.VLAN.P2PEnableSTUN || !def.VLAN.P2PEnableUPnP {
		t.Fatalf("STUN/UPnP must default on: %+v", def.VLAN)
	}

	// 2. Legacy settings.json missing P2P fields preserves true defaults for STUN/UPnP.
	legacy := `{"schema_version":1,"audio":{"capture_mode":"vad","vad_mode":"auto","vad_sensitivity":0.5,"vad_threshold_db":-45,"vad_hangover_ms":500,"noise_suppression":"medium","master_volume":1,"user_volumes":{}},"hotkeys":{"custom":{}},"logging":{"level":"info"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("load legacy: %v", err)
	}
	if !got.VLAN.P2PEnableSTUN || !got.VLAN.P2PEnableUPnP {
		t.Fatalf("legacy load must keep STUN/UPnP default true: %+v", got.VLAN)
	}

	// 3. Explicitly setting false must persist as false across reload.
	_, err = store.Update(func(cfg *Settings) error {
		cfg.VLAN.P2PEnableSTUN = false
		cfg.VLAN.P2PEnableUPnP = false
		cfg.VLAN.P2PCustomSTUNServers = " stun.cloudflare.com:3478 , stun.nextcloud.com:3478 "
		return nil
	})
	if err != nil {
		t.Fatalf("update false flags: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.VLAN.P2PEnableSTUN || reloaded.VLAN.P2PEnableUPnP {
		t.Fatalf("false STUN/UPnP flags must persist: %+v", reloaded.VLAN)
	}
	if reloaded.VLAN.P2PCustomSTUNServers != "stun.cloudflare.com:3478 , stun.nextcloud.com:3478" {
		t.Fatalf("unexpected trimmed custom servers: %q", reloaded.VLAN.P2PCustomSTUNServers)
	}

	// 4. Reject invalid custom STUN server entries.
	for _, bad := range []string{"badhost", ":3478", "stun.example.com:0", "stun.example.com:70000"} {
		_, err := store.Update(func(cfg *Settings) error {
			cfg.VLAN.P2PCustomSTUNServers = bad
			return nil
		})
		if err == nil {
			t.Fatalf("expected error for invalid STUN server %q", bad)
		}
	}
}

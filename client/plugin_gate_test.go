package client

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestPluginCmdGatePriorityAndRate(t *testing.T) {
	var g pluginCmdGate
	// Drain initial burst of 8.
	for i := 0; i < 8; i++ {
		if err := g.Acquire(context.Background(), PluginCmdPrioVLAN); err != nil {
			t.Fatalf("burst acquire %d failed: %v", i, err)
		}
	}

	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	enqueue := func(label string, prio PluginCmdPriority) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := g.Acquire(ctx, prio); err != nil {
				t.Errorf("%s acquire failed: %v", label, err)
				return
			}
			mu.Lock()
			order = append(order, label)
			mu.Unlock()
		}()
	}

	enqueue("screen", PluginCmdPrioScreen)
	time.Sleep(15 * time.Millisecond)
	enqueue("p2p", PluginCmdPrioP2P)
	time.Sleep(15 * time.Millisecond)
	enqueue("vlan", PluginCmdPrioVLAN)
	wg.Wait()

	if len(order) != 3 || order[0] != "vlan" || order[1] != "p2p" || order[2] != "screen" {
		t.Fatalf("expected priority order [vlan p2p screen], got %v", order)
	}
}

func TestPluginCmdGateUnified524Cooldown(t *testing.T) {
	var g pluginCmdGate
	g.RecordFlood(250 * time.Millisecond) // clamped to 500ms minimum

	shortCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if err := g.Acquire(shortCtx, PluginCmdPrioVLAN); err == nil {
		t.Fatal("expected cooldown to block Acquire past short context")
	}

	start := time.Now()
	ctx, cancel2 := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel2()
	if err := g.Acquire(ctx, PluginCmdPrioP2P); err != nil {
		t.Fatalf("acquire after cooldown failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 350*time.Millisecond {
		t.Fatalf("expected unified cooldown wait, got %v", elapsed)
	}
}

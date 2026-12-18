//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

func main() {
	listOnly := flag.Bool("list", false, "List paired Bluetooth devices supporting A2DP Sink and exit")
	index := flag.Int("index", 0, "1-based index from device list to connect")
	deviceID := flag.String("id", "", "Explicit WinRT DeviceId to connect (overrides -index)")
	passive := flag.Bool("passive", false, "Only call StartAsync() without OpenAsync(), letting the phone initiate playback")
	timeout := flag.Duration("timeout", 10*time.Second, "Timeout for enumerating Bluetooth devices")
	opTimeout := flag.Duration("op-timeout", 15*time.Second, "Timeout for StartAsync / OpenAsync operations")
	flag.Parse()

	if err := run(*listOnly, *index, *deviceID, *passive, *timeout, *opTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(1)
	}
}

func run(listOnly bool, index int, explicitID string, passive bool, enumTimeout, opTimeout time.Duration) error {
	// Capture Ctrl+C / SIGTERM early so async enumeration, StartAsync, and OpenAsync
	// can all be canceled cleanly and still run deferred IClosable::Close().
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup, err := initWinRT()
	if err != nil {
		return err
	}
	defer cleanup()

	var targetID, targetName string
	if explicitID != "" && !listOnly {
		targetID = explicitID
		targetName = explicitID
	} else {
		enumCtx, cancel := context.WithTimeout(sigCtx, enumTimeout)
		devices, err := ListAudioPlaybackDevices(enumCtx)
		cancel()
		if err != nil {
			if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
				fmt.Println("\nInterrupted during device enumeration.")
				return nil
			}
			return err
		}

		printDevices(devices)

		if listOnly || index == 0 {
			if len(devices) > 0 && !listOnly {
				fmt.Println("\nTip: pass -index 1 (or -id <DeviceId>) to connect and stream phone audio.")
			}
			return nil
		}

		if index < 1 || index > len(devices) {
			return fmt.Errorf("invalid -index %d (found %d device(s))", index, len(devices))
		}
		targetID = devices[index-1].ID
		targetName = devices[index-1].Name
	}

	fmt.Printf("\n[1/3] Creating AudioPlaybackConnection for %q...\n", targetName)
	conn, err := TryCreateConnection(targetID)
	if err != nil {
		return err
	}
	defer func() {
		fmt.Println("\nClosing Bluetooth audio playback connection...")
		if closeErr := conn.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "[WARN] Close error: %v\n", closeErr)
		} else {
			fmt.Println("Connection closed cleanly.")
		}
	}()

	fmt.Println("[2/3] Calling StartAsync() to register Windows A2DP Sink endpoint...")
	startCtx, startCancel := context.WithTimeout(sigCtx, opTimeout)
	err = conn.StartAsync(startCtx)
	startCancel()
	if err != nil {
		if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
			fmt.Println("\nInterrupted during StartAsync().")
			return nil
		}
		return err
	}

	if passive {
		fmt.Println("[3/3] Passive mode active. Now tap this PC on your phone's Bluetooth menu.")
	} else {
		fmt.Println("[3/3] Calling OpenAsync() to establish Bluetooth audio channel...")
		openCtx, openCancel := context.WithTimeout(sigCtx, opTimeout)
		res, err := conn.OpenAsync(openCtx)
		openCancel()
		if err != nil {
			if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
				fmt.Println("\nInterrupted during OpenAsync().")
				return nil
			}
			return err
		}
		fmt.Printf("      OpenAsync() result: Status=%s, ExtendedError=%s\n", res.Status, formatHRESULT(res.ExtendedError))
		if res.Status != OpenStatusSuccess {
			return fmt.Errorf("OpenAsync() did not succeed (status=%s, extendedError=%s); ensure phone Bluetooth is on and within range",
				res.Status, formatHRESULT(res.ExtendedError))
		}
	}

	curState, err := conn.State()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[WARN] Initial State() read failed: %v\n", err)
	} else {
		fmt.Printf("[%s] State: %s\n", time.Now().Format("15:04:05"), curState)
	}
	fmt.Println("Audio bridge is active. Play media on your phone to hear it on your PC default output.")
	fmt.Println("Press Ctrl+C to disconnect and exit.")

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	lastState := curState
	for {
		select {
		case <-sigCtx.Done():
			return nil
		case <-ticker.C:
			st, err := conn.State()
			if err != nil {
				fmt.Fprintf(os.Stderr, "[%s] [WARN] State() failed: %v\n", time.Now().Format("15:04:05"), err)
				continue
			}
			if st != lastState {
				fmt.Printf("[%s] State changed: %s -> %s\n", time.Now().Format("15:04:05"), lastState, st)
				lastState = st
			}
		}
	}
}

func printDevices(devices []Device) {
	if len(devices) == 0 {
		fmt.Println("No paired Bluetooth A2DP Sink devices found.")
		fmt.Println("Make sure your phone is paired in Windows Settings -> Bluetooth & devices.")
		return
	}
	fmt.Printf("Found %d paired Bluetooth audio device(s):\n", len(devices))
	for i, d := range devices {
		fmt.Printf("  [%d] %s (enabled=%v)\n      ID: %s\n", i+1, d.Name, d.IsEnabled, d.ID)
	}
}

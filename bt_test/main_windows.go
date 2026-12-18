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
	doubleOpen := flag.Bool("double-open", false, "Win11 workaround: after first OpenAsync succeeds, wait -reopen-delay, Close(), and re-open")
	reopenDelay := flag.Duration("reopen-delay", 1200*time.Millisecond, "Delay between first OpenAsync success and Close/re-open when -double-open is enabled")
	bounceOutput := flag.Bool("bounce-output", true, "Win11 workaround: switch default Core Audio render device to an alternate output and back after OpenAsync to wake A2DP Sink routing")
	bounceDelay := flag.Duration("bounce-delay", 300*time.Millisecond, "How long to stay on the temporary output device before switching back")
	timeout := flag.Duration("timeout", 10*time.Second, "Timeout for enumerating Bluetooth devices")
	opTimeout := flag.Duration("op-timeout", 15*time.Second, "Timeout for StartAsync / OpenAsync operations")
	flag.Parse()

	if err := run(*listOnly, *index, *deviceID, *passive, *doubleOpen, *reopenDelay, *bounceOutput, *bounceDelay, *timeout, *opTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(1)
	}
}

func run(listOnly bool, index int, explicitID string, passive, doubleOpen bool, reopenDelay time.Duration, bounceOutput bool, bounceDelay, enumTimeout, opTimeout time.Duration) error {
	// Capture Ctrl+C / SIGTERM early so async enumeration, StartAsync, OpenAsync,
	// and workaround delays can all be canceled cleanly and still run IClosable::Close().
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

	var activeConn *PlaybackConnection
	defer func() {
		if activeConn == nil {
			return
		}
		fmt.Println("\nClosing Bluetooth audio playback connection...")
		if closeErr := activeConn.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "[WARN] Close error: %v\n", closeErr)
		} else {
			fmt.Println("Connection closed cleanly.")
		}
	}()

	useDoubleOpen := doubleOpen && !passive
	pass1Label := ""
	if useDoubleOpen {
		pass1Label = "[Pass 1/2] "
	}

	conn, err := connectOnce(sigCtx, targetID, targetName, passive, opTimeout, pass1Label)
	if err != nil {
		if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
			fmt.Println("\nInterrupted during connection setup.")
			return nil
		}
		return err
	}
	activeConn = conn

	if useDoubleOpen {
		fmt.Printf("\n[Win11 Double-Open] Pass 1 succeeded; waiting %v before closing and re-opening...\n", reopenDelay)
		if err := sleepCtx(sigCtx, reopenDelay); err != nil {
			fmt.Println("\nInterrupted during double-open delay.")
			return nil
		}

		fmt.Println("[Win11 Double-Open] Closing Pass 1 connection...")
		if closeErr := activeConn.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "[WARN] Pass 1 Close error: %v\n", closeErr)
		}
		activeConn = nil

		conn2, err := connectOnce(sigCtx, targetID, targetName, false, opTimeout, "[Pass 2/2] ")
		if err != nil {
			if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
				fmt.Println("\nInterrupted during Pass 2 connection setup.")
				return nil
			}
			return err
		}
		activeConn = conn2
	}

	if bounceOutput && !passive {
		// Give Windows Audiosrv a brief moment to register the new A2DP Sink session before bouncing.
		if err := sleepCtx(sigCtx, 400*time.Millisecond); err != nil {
			fmt.Println("\nInterrupted before output route bounce.")
			return nil
		}
		fmt.Printf("\n[CoreAudio Bounce] Switching default render endpoint temporarily (%v) and back...\n", bounceDelay)
		origID, tempID, err := BounceDefaultAudioOutput(sigCtx, bounceDelay)
		if err != nil {
			if sigCtx.Err() != nil && errors.Is(err, context.Canceled) {
				fmt.Println("\nInterrupted during output route bounce (original endpoint restored).")
				return nil
			}
			fmt.Fprintf(os.Stderr, "[WARN] CoreAudio bounce failed: %v\n", err)
		} else {
			fmt.Printf("[CoreAudio Bounce] Done: %s -> %s -> %s\n", origID, tempID, origID)
		}
	}

	curState, err := activeConn.State()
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
			st, err := activeConn.State()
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

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func connectOnce(sigCtx context.Context, targetID, targetName string, passive bool, opTimeout time.Duration, prefix string) (*PlaybackConnection, error) {
	fmt.Printf("\n%s[1/3] Creating AudioPlaybackConnection for %q...\n", prefix, targetName)
	conn, err := TryCreateConnection(targetID)
	if err != nil {
		return nil, err
	}

	fmt.Printf("%s[2/3] Calling StartAsync() to register Windows A2DP Sink endpoint...\n", prefix)
	startCtx, startCancel := context.WithTimeout(sigCtx, opTimeout)
	err = conn.StartAsync(startCtx)
	startCancel()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	if passive {
		fmt.Printf("%s[3/3] Passive mode active. Now tap this PC on your phone's Bluetooth menu.\n", prefix)
		return conn, nil
	}

	fmt.Printf("%s[3/3] Calling OpenAsync() to establish Bluetooth audio channel...\n", prefix)
	openCtx, openCancel := context.WithTimeout(sigCtx, opTimeout)
	res, err := conn.OpenAsync(openCtx)
	openCancel()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	fmt.Printf("%s      OpenAsync() result: Status=%s, ExtendedError=%s\n", prefix, res.Status, formatHRESULT(res.ExtendedError))
	if res.Status != OpenStatusSuccess {
		_ = conn.Close()
		return nil, fmt.Errorf("OpenAsync() did not succeed (status=%s, extendedError=%s); ensure phone Bluetooth is on and within range",
			res.Status, formatHRESULT(res.ExtendedError))
	}
	return conn, nil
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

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
	"strings"
	"syscall"
	"time"
)

func main() {
	listOnly := flag.Bool("list", false, "List paired Bluetooth devices supporting A2DP Sink and exit")
	listSessions := flag.Bool("list-sessions", false, "List active WASAPI render sessions on the default output device and exit")
	index := flag.Int("index", 0, "1-based index from device list to connect")
	deviceID := flag.String("id", "", "Explicit WinRT DeviceId to connect (overrides -index)")
	passive := flag.Bool("passive", false, "Only call StartAsync() without OpenAsync(), letting the phone initiate playback")
	bounceMode := flag.String("bounce-mode", "session", "Win11 audio route wake-up mode after OpenAsync: session | global | none")
	bounceDelay := flag.Duration("bounce-delay", 250*time.Millisecond, "Delay before restoring the output endpoint during route bounce")
	doubleOpen := flag.Bool("double-open", false, "Optional workaround: after first OpenAsync succeeds, wait -reopen-delay, Close(), and re-open")
	reopenDelay := flag.Duration("reopen-delay", 1200*time.Millisecond, "Delay between first OpenAsync success and Close/re-open when -double-open is enabled")
	timeout := flag.Duration("timeout", 10*time.Second, "Timeout for enumerating Bluetooth devices")
	opTimeout := flag.Duration("op-timeout", 15*time.Second, "Timeout for StartAsync / OpenAsync operations")
	flag.Parse()

	if err := run(*listOnly, *listSessions, *index, *deviceID, *passive, strings.ToLower(strings.TrimSpace(*bounceMode)), *bounceDelay, *doubleOpen, *reopenDelay, *timeout, *opTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(1)
	}
}

func run(listOnly, listSessions bool, index int, explicitID string, passive bool, bounceMode string, bounceDelay time.Duration, doubleOpen bool, reopenDelay, enumTimeout, opTimeout time.Duration) error {
	// Capture Ctrl+C / SIGTERM early so async enumeration, StartAsync, OpenAsync,
	// and workaround steps can all be canceled cleanly and still run IClosable::Close().
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup, err := initWinRT()
	if err != nil {
		return err
	}
	defer cleanup()

	if listSessions {
		sessions, err := ListDefaultRenderSessions()
		if err != nil {
			return err
		}
		printSessions(sessions)
		return nil
	}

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
		if reopenDelay > 0 {
			timer := time.NewTimer(reopenDelay)
			select {
			case <-sigCtx.Done():
				timer.Stop()
				fmt.Println("\nInterrupted during double-open delay.")
				return nil
			case <-timer.C:
			}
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

	if !passive {
		switch bounceMode {
		case "session":
			fmt.Printf("\n[Session Route Bounce] Switching only the A2DP Sink session output for %v and resetting to Default...\n", bounceDelay)
			matched, altID, bounceErr := BounceSessionAudioEndpoint(sigCtx, targetName, bounceDelay)
			if bounceErr != nil {
				if sigCtx.Err() != nil && errors.Is(bounceErr, context.Canceled) {
					fmt.Println("\nInterrupted during session route bounce (reset to Default).")
					return nil
				}
				fmt.Fprintf(os.Stderr, "[WARN] Session route bounce failed: %v\n", bounceErr)
			} else {
				fmt.Printf("[Session Route Bounce] Done (PID=%d, Session=%q, bounced via %s -> reset to Default).\n",
					matched.PID, matched.DisplayName, altID)
			}
		case "global":
			fmt.Printf("\n[Global Route Bounce] Switching system default output endpoint for %v and restoring...\n", bounceDelay)
			origID, altID, bounceErr := BounceDefaultAudioEndpoint(sigCtx, bounceDelay)
			if bounceErr != nil {
				if sigCtx.Err() != nil && errors.Is(bounceErr, context.Canceled) {
					fmt.Println("\nInterrupted during global route bounce (original default restored).")
					return nil
				}
				fmt.Fprintf(os.Stderr, "[WARN] Global route bounce failed: %v\n", bounceErr)
			} else {
				fmt.Printf("[Global Route Bounce] Done (bounced via %s -> restored %s).\n", altID, origID)
			}
		case "none", "":
			// Route bounce disabled.
		default:
			return fmt.Errorf("invalid -bounce-mode %q (expected: session | global | none)", bounceMode)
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

func printSessions(sessions []AudioSessionInfo) {
	if len(sessions) == 0 {
		fmt.Println("No active audio render sessions found on the default output device.")
		return
	}
	fmt.Printf("Found %d audio render session(s) on default output:\n", len(sessions))
	for i, s := range sessions {
		fmt.Printf("  [%d] PID=%d system=%v name=%q\n      ID: %s\n", i+1, s.PID, s.IsSystem, s.DisplayName, s.Identifier)
	}
}

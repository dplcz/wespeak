//go:build !android && !ios

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"ts3client/client"
	"ts3client/protocol"
)

const ctlTokenHeader = "X-TS3VLAN-Token"

type nodeStatusSnapshot struct {
	Timestamp         time.Time             `json:"timestamp"`
	UptimeSec         float64               `json:"uptimeSec"`
	OwnClientID       protocol.ClientId     `json:"ownClientId"`
	ChannelName       string                `json:"channelName,omitempty"`
	PingRTTMs         float64               `json:"pingRttMs"`
	VoiceEnabled      bool                  `json:"voiceEnabled"`
	VoiceTalking      bool                  `json:"voiceTalking"`
	VoiceWhispering   bool                  `json:"voiceWhispering"`
	PacketsSentSpeech uint64                `json:"packetsSentSpeech"`
	PacketsRecvSpeech uint64                `json:"packetsRecvSpeech"`
	PacketsSentData   uint64                `json:"packetsSentData"`
	PacketsRecvData   uint64                `json:"packetsRecvData"`
	VLAN              client.VLANStatus     `json:"vlan"`
	P2P               client.VLANP2PStatus  `json:"p2p,omitempty"`
	Relay             client.VLANRelayStats `json:"relay"`
	TUN               client.VLANTUNStatus  `json:"tun"`
}

type ctlBenchReq struct {
	Peer       string `json:"peer"`
	Sizes      []int  `json:"sizes"`
	Count      int    `json:"count"`
	IntervalMs int    `json:"intervalMs"`
	SettleMs   int    `json:"settleMs"`
}

type ctlFwdReq struct {
	Proto      string `json:"proto"`
	ListenAddr string `json:"listenAddr"`
	Peer       string `json:"peer"`
	RemotePort uint16 `json:"remotePort"`
}

type ctlIDReq struct {
	ID string `json:"id"`
}

type ctlExposeReq struct {
	Proto  string `json:"proto"`
	Port   uint16 `json:"port"`
	Target string `json:"target"`
}

type ctlErrorResp struct {
	Error string `json:"error"`
}

func validateLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid loopback control address %q: %w", addr, err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return fmt.Errorf("control address %q must be loopback (127.0.0.1 / ::1 / localhost)", addr)
	}
	return nil
}

func startControlServer(addr, token string, node *vlanNode) (*http.Server, string, error) {
	if err := validateLoopbackAddr(addr); err != nil {
		return nil, "", err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "access permissions") || strings.Contains(strings.ToLower(err.Error()), "forbidden") {
			return nil, "", fmt.Errorf("%w (port may fall in a Windows Hyper-V/WSL2 excluded range; check `netsh interface ipv4 show excludedportrange protocol=tcp` or try -ctl 127.0.0.1:27777)", err)
		}
		return nil, "", err
	}

	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	writeErr := func(w http.ResponseWriter, code int, err error) {
		writeJSON(w, code, ctlErrorResp{Error: err.Error()})
	}
	authOK := func(r *http.Request) bool {
		return token == "" || r.Header.Get(ctlTokenHeader) == token
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		writeJSON(w, http.StatusOK, node.status())
	})
	mux.HandleFunc("/off", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		if err := node.disable(r.Context()); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "disabled"})
	})
	mux.HandleFunc("/p2p/retry", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		var req ctlIDReq
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		var peerID protocol.ClientId
		if strings.TrimSpace(req.ID) != "" && !strings.EqualFold(strings.TrimSpace(req.ID), "all") {
			id, err := node.resolvePeerID(req.ID)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			peerID = id
		}
		node.c.RetryVLANP2P(r.Context(), peerID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "retrying", "peerId": peerID})
	})
	mux.HandleFunc("/bench", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		var req ctlBenchReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		peerID, err := node.resolvePeerID(req.Peer)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		cfg := client.VLANBenchConfig{
			Sizes: req.Sizes,
			Count: req.Count,
		}
		if req.IntervalMs > 0 {
			cfg.Interval = time.Duration(req.IntervalMs) * time.Millisecond
		}
		if req.SettleMs > 0 {
			cfg.SettleWait = time.Duration(req.SettleMs) * time.Millisecond
		}
		rep, err := node.c.RunVLANBench(r.Context(), peerID, cfg)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})
	mux.HandleFunc("/fwd", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		var req ctlFwdReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		fw, err := node.c.AddVLANForward(req.Proto, req.ListenAddr, req.Peer, req.RemotePort)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, fw)
	})
	mux.HandleFunc("/unfwd", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		var req ctlIDReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := node.c.RemoveVLANForward(req.ID); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"removed": req.ID})
	})
	mux.HandleFunc("/expose", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			writeErr(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		var req ctlExposeReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := node.c.ExposeVLANPort(req.Proto, req.Port, req.Target); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, req)
	})

	srv := &http.Server{Handler: mux}
	go func() {
		_ = srv.Serve(ln)
	}()
	return srv, ln.Addr().String(), nil
}

func doControlCall(ctx context.Context, addr, token, method, path string, body any, out any) error {
	if err := validateLoopbackAddr(addr); err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(ctlTokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var er ctlErrorResp
		if json.Unmarshal(raw, &er) == nil && er.Error != "" {
			return fmt.Errorf("control %s: %s", path, er.Error)
		}
		return fmt.Errorf("control %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

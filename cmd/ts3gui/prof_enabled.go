//go:build prof

package main

import (
	"flag"
	"log"
	"net/http"
	_ "net/http/pprof"
	"runtime"
	"time"
)

var (
	pprofAddr      = flag.String("pprof", "", "optional pprof HTTP listen address, e.g. 127.0.0.1:6060")
	memLogInterval = flag.Duration("mem-log", 0, "optional periodic Go MemStats log interval, e.g. 5s")
)

func startProfiling() func() {
	if *pprofAddr != "" {
		addr := *pprofAddr
		go func() {
			log.Printf("ts3gui: pprof listening on http://%s/debug/pprof/", addr)
			if err := http.ListenAndServe(addr, nil); err != nil {
				log.Printf("ts3gui: pprof server stopped: %v", err)
			}
		}()
	}

	if *memLogInterval <= 0 {
		return func() {}
	}
	stopCh := make(chan struct{})
	interval := *memLogInterval
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		logMemStats("startup")
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				logMemStats("tick")
			}
		}
	}()
	return func() {
		close(stopCh)
	}
}

func logMemStats(tag string) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	goCommittedMB := float64(ms.Sys-ms.HeapReleased) / (1024 * 1024)
	log.Printf("[mem:%s] HeapAlloc=%.1fMB HeapInuse=%.1fMB HeapIdle=%.1fMB HeapReleased=%.1fMB GoCommitted=%.1fMB Sys=%.1fMB Goroutines=%d NumGC=%d",
		tag,
		float64(ms.HeapAlloc)/(1024*1024),
		float64(ms.HeapInuse)/(1024*1024),
		float64(ms.HeapIdle)/(1024*1024),
		float64(ms.HeapReleased)/(1024*1024),
		goCommittedMB,
		float64(ms.Sys)/(1024*1024),
		runtime.NumGoroutine(),
		ms.NumGC,
	)
}

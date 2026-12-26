package store

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// MaxBBCodeImageBytes caps the compressed download size for any remote [img] asset.
	MaxBBCodeImageBytes = 2 << 20 // 2 MiB
	// BBCodeImageTimeout bounds each remote [img] download request.
	BBCodeImageTimeout = 8 * time.Second

	maxBBCodeURLLen           = 2048
	maxBBCodeRedirects        = 3
	maxBBCodeImageDim         = 2048
	maxBBCodeImagePixels      = int64(maxBBCodeImageDim) * int64(maxBBCodeImageDim)
	maxBBCodeImageRenderedW   = 512
	maxBBCodeImageRenderedH   = 384
	remoteImageCacheLimit     = 32
	maxConcurrentRemoteImages = 3
)

// RemoteImageStatus describes the lifecycle state of a lazily fetched BBCode [img] URL.
type RemoteImageStatus int

const (
	RemoteImageIdle RemoteImageStatus = iota
	RemoteImageLoading
	RemoteImageReady
	RemoteImageFailed
	RemoteImageTooLarge
	RemoteImageBlocked
)

// RemoteImageResult is returned by AppStore.BBCodeImage on the UI thread.
type RemoteImageResult struct {
	Bitmap *ui.Bitmap
	Status RemoteImageStatus
}

type remoteImageEntry struct {
	bitmap   *ui.Bitmap
	status   RemoteImageStatus
	lastUsed time.Time
	retryAt  time.Time
}

// All cache mutations run on the UI thread. A reconnect or disconnect discards the cache.
type remoteImageCache struct {
	ctx     context.Context
	cancel  context.CancelFunc
	entries map[string]remoteImageEntry
	loading map[string]bool
}

var (
	blockedIPPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("255.255.255.255/32"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
	}

	defaultBBCodeImageClient = newSafeBBCodeImageClient()
)

// ValidateBBCodeURL verifies that raw is a safe, absolute http/https URL suitable for user-clicked links.
// It rejects script/data/file schemes, local paths, scheme-relative URLs, and whitespace/control injection.
func ValidateBBCodeURL(raw string) (string, bool) {
	u, ok := parseSafeHTTPURL(raw)
	if !ok {
		return "", false
	}
	return u.String(), true
}

// ValidateBBCodeImageURL verifies that raw is a safe public http/https URL suitable for automatic remote fetching.
// In addition to ValidateBBCodeURL, it rejects localhost, *.local, and non-public/obfuscated numeric IP hosts.
func ValidateBBCodeImageURL(raw string) (string, bool) {
	u, ok := parseSafeHTTPURL(raw)
	if !ok {
		return "", false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if isBlockedImageHost(host) {
		return "", false
	}
	return u.String(), true
}

func parseSafeHTTPURL(raw string) (*url.URL, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" || len(s) > maxBBCodeURLLen {
		return nil, false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return nil, false
		}
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, false
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil {
		return nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, false
	}
	if u.Host == "" || strings.Contains(u.Host, `\`) {
		return nil, false
	}
	if u.Hostname() == "" {
		return nil, false
	}
	u.Scheme = scheme
	return u, true
}

func isBlockedImageHost(host string) bool {
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return isBlockedIP(ip)
	}
	// Reject non-canonical numeric IPv4 forms (e.g. 2130706433, 0x7f000001, 0177.0.0.1, 127.1).
	if looksLikeNonCanonicalIPv4(host) {
		return true
	}
	return false
}

func looksLikeNonCanonicalIPv4(host string) bool {
	labels := strings.Split(host, ".")
	if len(labels) == 0 || len(labels) > 4 {
		return false
	}
	for _, lbl := range labels {
		if lbl == "" {
			return true
		}
		if _, err := strconv.ParseUint(lbl, 0, 64); err != nil {
			return false
		}
	}
	return true
}

func isBlockedIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, prefix := range blockedIPPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func newSafeBBCodeImageClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil, // Bypass env proxies so SSRF IP guards cannot be bypassed remotely.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			host = strings.TrimSuffix(strings.ToLower(host), ".")
			if isBlockedImageHost(host) {
				return nil, errBlockedImageTarget
			}
			ips, err := resolvePublicIPs(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			if lastErr == nil {
				lastErr = errBlockedImageTarget
			}
			return nil, lastErr
		},
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   BBCodeImageTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxBBCodeRedirects {
				return errors.New("too many redirects")
			}
			if _, ok := ValidateBBCodeImageURL(req.URL.String()); !ok {
				return errBlockedImageTarget
			}
			return nil
		},
	}
}

var errBlockedImageTarget = errors.New("blocked remote image target")

func resolvePublicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(ip) {
			return nil, errBlockedImageTarget
		}
		return []netip.Addr{ip.Unmap()}, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errBlockedImageTarget
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if isBlockedIP(a) {
			return nil, errBlockedImageTarget
		}
		out = append(out, a.Unmap())
	}
	return out, nil
}

func (sess *SessionState) remoteImageCache() *remoteImageCache {
	if sess.remoteImages == nil {
		ctx, cancel := context.WithCancel(context.Background())
		sess.remoteImages = &remoteImageCache{
			ctx:     ctx,
			cancel:  cancel,
			entries: make(map[string]remoteImageEntry),
			loading: make(map[string]bool),
		}
	}
	return sess.remoteImages
}

func (sess *SessionState) clearRemoteImages() {
	if sess.remoteImages != nil {
		sess.remoteImages.cancel()
		sess.remoteImages = nil
	}
}

func (cache *remoteImageCache) put(urlKey string, bitmap *ui.Bitmap, status RemoteImageStatus) {
	now := time.Now()
	entry := remoteImageEntry{bitmap: bitmap, status: status, lastUsed: now}
	if status != RemoteImageReady {
		entry.retryAt = now.Add(time.Minute)
	}
	cache.entries[urlKey] = entry
	if len(cache.entries) > remoteImageCacheLimit {
		oldest := urlKey
		for k, v := range cache.entries {
			if v.lastUsed.Before(cache.entries[oldest].lastUsed) {
				oldest = k
			}
		}
		delete(cache.entries, oldest)
	}
}

// BBCodeImage lazily fetches, validates, downscales, and caches a safe remote [img] URL.
// Unsafe protocols/local paths/private hosts are blocked without network requests.
func (s *AppStore) BBCodeImage(rawURL string) RemoteImageResult {
	if s == nil || !s.IsConnected() {
		if _, ok := ValidateBBCodeImageURL(rawURL); !ok {
			return RemoteImageResult{Status: RemoteImageBlocked}
		}
		return RemoteImageResult{Status: RemoteImageIdle}
	}
	sess := s.Session()
	cache := sess.remoteImageCache()
	return s.fetchRemoteImageIntoCache(cache, func() bool {
		return sess.remoteImages == cache
	}, rawURL)
}

// HostMessageBBCodeImage lazily fetches safe remote [img] assets shown inside the
// application-scoped HostMessageModal, allowing modalquit messages to still render
// images after the session has disconnected. Cache entries are cleared when the modal closes.
func (s *AppStore) HostMessageBBCodeImage(rawURL string) RemoteImageResult {
	safeURL, ok := ValidateBBCodeImageURL(rawURL)
	if !ok {
		return RemoteImageResult{Status: RemoteImageBlocked}
	}
	if s == nil || !s.HostMessageModal.Open {
		return RemoteImageResult{Status: RemoteImageIdle}
	}
	m := &s.HostMessageModal
	if m.images == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.images = &remoteImageCache{
			ctx:     ctx,
			cancel:  cancel,
			entries: make(map[string]remoteImageEntry),
			loading: make(map[string]bool),
		}
	}
	cache := m.images
	return s.fetchRemoteImageIntoCache(cache, func() bool {
		return s.HostMessageModal.Open && s.HostMessageModal.images == cache
	}, safeURL)
}

func (s *AppStore) fetchRemoteImageIntoCache(cache *remoteImageCache, valid func() bool, rawURL string) RemoteImageResult {
	safeURL, ok := ValidateBBCodeImageURL(rawURL)
	if !ok {
		return RemoteImageResult{Status: RemoteImageBlocked}
	}
	if v, found := cache.entries[safeURL]; found && (v.status == RemoteImageReady || time.Now().Before(v.retryAt)) {
		v.lastUsed = time.Now()
		cache.entries[safeURL] = v
		return RemoteImageResult{Bitmap: v.bitmap, Status: v.status}
	}
	if cache.loading[safeURL] {
		return RemoteImageResult{Status: RemoteImageLoading}
	}
	if len(cache.loading) >= maxConcurrentRemoteImages {
		return RemoteImageResult{Status: RemoteImageLoading}
	}
	cache.loading[safeURL] = true
	configDir := s.cacheConfigDir()
	diskKey, hasDiskKey := bbcodeDiskKey(safeURL)
	client := defaultBBCodeImageClient
	allowLoopback := false
	if s.bbcodeImageClient != nil {
		client = s.bbcodeImageClient
		allowLoopback = true
	}
	go func() {
		var img *image.NRGBA
		var status RemoteImageStatus
		var dc *diskCache
		if hasDiskKey && configDir != "" {
			dc = newBBCodeDiskCache(configDir)
			if cached, ok := dc.get(diskKey); ok {
				if decoded, valid := decodeAndBoundImage(cached, maxBBCodeImageRenderedW, maxBBCodeImageRenderedH); valid && decoded != nil {
					img, status = decoded, RemoteImageReady
				} else {
					dc.remove(diskKey)
				}
			}
		}
		if img == nil {
			if cache.ctx.Err() != nil {
				s.DispatchUI(func() {
					delete(cache.loading, safeURL)
				})
				return
			}
			ctx, cancel := context.WithTimeout(cache.ctx, BBCodeImageTimeout)
			img, status = fetchAndSanitizeBBCodeImage(ctx, client, safeURL, allowLoopback)
			cancel()
			if status == RemoteImageReady && img != nil && dc != nil && cache.ctx.Err() == nil {
				var buf bytes.Buffer
				if err := png.Encode(&buf, img); err == nil && buf.Len() > 0 {
					_ = dc.put(diskKey, buf.Bytes())
				}
			}
		}
		s.DispatchUI(func() {
			delete(cache.loading, safeURL)
			if !valid() {
				return
			}
			var bmp *ui.Bitmap
			if status == RemoteImageReady && img != nil {
				bmp = ui.NewBitmap(img)
			} else if status == RemoteImageReady {
				status = RemoteImageFailed
			}
			cache.put(safeURL, bmp, status)
		})
	}()
	return RemoteImageResult{Status: RemoteImageLoading}
}

func fetchAndSanitizeBBCodeImage(ctx context.Context, client *http.Client, rawURL string, allowLoopback bool) (*image.NRGBA, RemoteImageStatus) {
	return fetchAndSanitizeImage(ctx, client, rawURL, allowLoopback, maxBBCodeImageRenderedW, maxBBCodeImageRenderedH)
}

func fetchAndSanitizeImage(ctx context.Context, client *http.Client, rawURL string, allowLoopback bool, maxW, maxH int) (*image.NRGBA, RemoteImageStatus) {
	if allowLoopback {
		if _, ok := ValidateBBCodeURL(rawURL); !ok {
			return nil, RemoteImageBlocked
		}
	} else {
		if _, ok := ValidateBBCodeImageURL(rawURL); !ok {
			return nil, RemoteImageBlocked
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, RemoteImageBlocked
	}
	req.Header.Set("Accept", "image/png,image/jpeg,image/gif,image/webp,*/*;q=0.1")
	req.Header.Set("User-Agent", "WeSpeak")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedImageTarget) {
			return nil, RemoteImageBlocked
		}
		return nil, RemoteImageFailed
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, RemoteImageFailed
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		if mediaType, _, parseErr := mime.ParseMediaType(ct); parseErr == nil {
			mediaType = strings.ToLower(mediaType)
			if strings.HasPrefix(mediaType, "text/") ||
				mediaType == "image/svg+xml" ||
				mediaType == "application/xhtml+xml" ||
				mediaType == "application/xml" ||
				mediaType == "application/javascript" ||
				mediaType == "application/json" {
				return nil, RemoteImageFailed
			}
		}
	}
	if resp.ContentLength > MaxBBCodeImageBytes {
		return nil, RemoteImageTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBBCodeImageBytes+1))
	if err != nil {
		return nil, RemoteImageFailed
	}
	if len(data) == 0 {
		return nil, RemoteImageFailed
	}
	if len(data) > MaxBBCodeImageBytes {
		return nil, RemoteImageTooLarge
	}

	scaled, ok := decodeAndBoundImage(data, maxW, maxH)
	if !ok {
		return nil, RemoteImageFailed
	}
	return scaled, RemoteImageReady
}

func decodeAndBoundBBCodeImage(data []byte) (*image.NRGBA, bool) {
	return decodeAndBoundImage(data, maxBBCodeImageRenderedW, maxBBCodeImageRenderedH)
}

func decodeAndBoundImage(data []byte, maxW, maxH int) (*image.NRGBA, bool) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	switch format {
	case "png", "jpeg", "gif", "webp":
	default:
		return nil, false
	}
	if cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > maxBBCodeImageDim || cfg.Height > maxBBCodeImageDim ||
		int64(cfg.Width)*int64(cfg.Height) > maxBBCodeImagePixels {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 {
		return nil, false
	}
	dw, dh := fitWithinBounds(w, h, maxW, maxH)
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	if dw == w && dh == h {
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	} else {
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	}
	return dst, true
}

func fitWithinBounds(w, h, maxW, maxH int) (int, int) {
	if w <= maxW && h <= maxH {
		return w, h
	}
	scaleW := float64(maxW) / float64(w)
	scaleH := float64(maxH) / float64(h)
	scale := min(scaleW, scaleH)
	dw := max(1, int(float64(w)*scale+0.5))
	dh := max(1, int(float64(h)*scale+0.5))
	return dw, dh
}

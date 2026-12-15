package proxy

import (
	"io"
	"math/rand"
	"strings"
	"time"
)

const throttleChunkSize = 4096

// ResolveThrottleProfile expands preset profiles into concrete kbps and latency parameters.
func ResolveThrottleProfile(cfg ThrottleConfig) (downKbps, upKbps, latencyMs, jitterMs int) {
	if !cfg.Enabled {
		return 0, 0, 0, 0
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Preset)) {
	case "none":
		return 0, 0, 0, 0
	case "wifi":
		return 30000, 15000, 10, 5
	case "4g":
		return 4000, 1500, 80, 20
	case "3g":
		return 750, 250, 250, 60
	default: // custom
		return cfg.DownlinkKbps, cfg.UplinkKbps, cfg.LatencyMs, cfg.JitterMs
	}
}

// ThrottleMatchesHost checks whether throttle should apply to the given host.
func ThrottleMatchesHost(cfg ThrottleConfig, host string) bool {
	if !cfg.Enabled {
		return false
	}
	if len(cfg.MatchDomains) == 0 {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(host))
	for _, pat := range cfg.MatchDomains {
		if WildcardMatch(strings.ToLower(pat), h) {
			return true
		}
	}
	return false
}

type tokenBucket struct {
	bytesPerSec float64
	tokens      float64
	burst       float64
	last        time.Time
}

func newTokenBucket(kbps int) *tokenBucket {
	if kbps <= 0 {
		return nil
	}
	// kbps = kilobits per second -> bytes per second = kbps * 1000 / 8 = kbps * 125
	bps := float64(kbps) * 125.0
	burst := bps * 0.25
	if burst < throttleChunkSize {
		burst = throttleChunkSize
	}
	return &tokenBucket{
		bytesPerSec: bps,
		tokens:      0, // start empty so even short bursts feel real bandwidth pacing
		burst:       burst,
		last:        time.Now(),
	}
}

func (tb *tokenBucket) wait(n int) {
	if tb == nil || n <= 0 {
		return
	}
	now := time.Now()
	elapsed := now.Sub(tb.last).Seconds()
	tb.last = now
	tb.tokens += elapsed * tb.bytesPerSec
	if tb.tokens > tb.burst {
		tb.tokens = tb.burst
	}
	tb.tokens -= float64(n)
	if tb.tokens < 0 {
		sleepSec := (-tb.tokens) / tb.bytesPerSec
		if sleepSec > 0 {
			time.Sleep(time.Duration(sleepSec * float64(time.Second)))
			tb.last = time.Now()
			tb.tokens = 0
		}
	}
}

type throttledReader struct {
	r          io.Reader
	bucket     *tokenBucket
	latency    time.Duration
	latencyHit bool
}

// WrapThrottledReader wraps r with optional initial latency and bandwidth throttling in kbps.
func WrapThrottledReader(r io.Reader, kbps int, latencyMs int) io.Reader {
	if kbps <= 0 && latencyMs <= 0 {
		return r
	}
	return &throttledReader{
		r:       r,
		bucket:  newTokenBucket(kbps),
		latency: time.Duration(latencyMs) * time.Millisecond,
	}
}

func (t *throttledReader) Read(p []byte) (int, error) {
	if !t.latencyHit {
		t.latencyHit = true
		if t.latency > 0 {
			time.Sleep(t.latency)
		}
	}
	if t.bucket != nil && len(p) > throttleChunkSize {
		p = p[:throttleChunkSize]
	}
	n, err := t.r.Read(p)
	if n > 0 && t.bucket != nil {
		t.bucket.wait(n)
	}
	return n, err
}

type throttledWriter struct {
	w          io.Writer
	bucket     *tokenBucket
	latency    time.Duration
	latencyHit bool
}

// WrapThrottledWriter wraps w with optional initial latency and bandwidth throttling in kbps.
func WrapThrottledWriter(w io.Writer, kbps int, latencyMs int) io.Writer {
	if kbps <= 0 && latencyMs <= 0 {
		return w
	}
	return &throttledWriter{
		w:       w,
		bucket:  newTokenBucket(kbps),
		latency: time.Duration(latencyMs) * time.Millisecond,
	}
}

func (t *throttledWriter) Write(p []byte) (int, error) {
	if !t.latencyHit {
		t.latencyHit = true
		if t.latency > 0 {
			time.Sleep(t.latency)
		}
	}
	if t.bucket == nil {
		return t.w.Write(p)
	}
	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > throttleChunkSize {
			chunk = p[:throttleChunkSize]
		}
		t.bucket.wait(len(chunk))
		n, err := t.w.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
		p = p[n:]
	}
	return written, nil
}

// ComputeJitteredLatency returns latencyMs plus a random jitter in [0, jitterMs].
func ComputeJitteredLatency(latencyMs, jitterMs int) int {
	if latencyMs < 0 {
		latencyMs = 0
	}
	if jitterMs <= 0 {
		return latencyMs
	}
	return latencyMs + rand.Intn(jitterMs+1)
}

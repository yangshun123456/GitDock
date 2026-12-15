package proxy

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"
)

func TestBreakpointLifecycleAndThrottle(t *testing.T) {
	var hitMu sync.Mutex
	var hitIDs []string
	var resolvedIDs []string

	bm := NewBreakpointManager(120, func(item BreakpointItem) {
		hitMu.Lock()
		hitIDs = append(hitIDs, item.ID)
		hitMu.Unlock()
	}, func(id string) {
		hitMu.Lock()
		resolvedIDs = append(resolvedIDs, id)
		hitMu.Unlock()
	})

	// 1. Pause & Resolve with modified body.
	doneCh := make(chan BreakpointDecision, 1)
	go func() {
		dec := bm.Pause(context.Background(), BreakpointItem{
			ID:      "bp-1",
			EntryID: "entry-1",
			Stage:   BreakpointStageRequest,
			Method:  "POST",
			URL:     "https://api.example.com/pay",
			Body:    `{"amount":100}`,
		})
		doneCh <- dec
	}()

	waitForPending(t, bm, 1)
	if err := bm.Resolve(BreakpointDecision{
		ID:           "bp-1",
		Action:       BreakpointActionContinue,
		Body:         `{"amount":1}`,
		BodyModified: true,
	}); err != nil {
		t.Fatalf("Resolve bp-1 failed: %v", err)
	}
	dec := <-doneCh
	if dec.Action != BreakpointActionContinue || dec.Body != `{"amount":1}` || !dec.BodyModified {
		t.Fatalf("unexpected decision: %+v", dec)
	}

	// 2. [Review Focus #5] Timeout auto-continue.
	bm.SetTimeoutDuration(60 * time.Millisecond)
	start := time.Now()
	dec = bm.Pause(context.Background(), BreakpointItem{
		ID:    "bp-timeout",
		Stage: BreakpointStageResponse,
	})
	elapsed := time.Since(start)
	if dec.Action != BreakpointActionContinue {
		t.Fatalf("expected timeout auto-continue, got %+v", dec)
	}
	if elapsed < 45*time.Millisecond || elapsed > 1*time.Second {
		t.Fatalf("unexpected timeout elapsed: %v", elapsed)
	}

	// 3. [Review Focus #5] ReleaseAll unblocks all concurrent pauses immediately.
	bm.SetTimeoutDuration(30 * time.Second)
	var wg sync.WaitGroup
	wg.Add(2)
	for _, id := range []string{"bp-a", "bp-b"} {
		id := id
		go func() {
			defer wg.Done()
			d := bm.Pause(context.Background(), BreakpointItem{ID: id, Stage: BreakpointStageRequest})
			if d.Action != BreakpointActionContinue {
				t.Errorf("expected continue on ReleaseAll for %s, got %+v", id, d)
			}
		}()
	}
	waitForPending(t, bm, 2)
	bm.ReleaseAll()

	releaseDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(releaseDone)
	}()
	select {
	case <-releaseDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("ReleaseAll did not unblock pending breakpoints promptly")
	}
	if bm.PendingCount() != 0 {
		t.Fatalf("expected 0 pending breakpoints after ReleaseAll, got %d", bm.PendingCount())
	}

	// 4. Throttle reader & writer preserve bytes and enforce lower-bound latency + bandwidth pacing.
	payload := bytes.Repeat([]byte("A"), 10*1024) // 10 KiB at 400 kbps (50 KB/s) -> ~200ms + 40ms latency
	t0 := time.Now()
	got, err := io.ReadAll(WrapThrottledReader(bytes.NewReader(payload), 400, 40))
	dt := time.Since(t0)
	if err != nil {
		t.Fatalf("throttled read failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("throttled payload corrupted: len=%d", len(got))
	}
	if dt < 150*time.Millisecond {
		t.Fatalf("expected throttled read >= 150ms, got %v", dt)
	}

	var out bytes.Buffer
	t1 := time.Now()
	w := WrapThrottledWriter(&out, 400, 30)
	if _, err := w.Write(payload); err != nil {
		t.Fatalf("throttled write failed: %v", err)
	}
	dtW := time.Since(t1)
	if !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("throttled write payload corrupted")
	}
	if dtW < 140*time.Millisecond {
		t.Fatalf("expected throttled write >= 140ms, got %v", dtW)
	}
}

func waitForPending(t *testing.T, bm *BreakpointManager, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bm.PendingCount() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d pending breakpoints, got %d", want, bm.PendingCount())
}

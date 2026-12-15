package proxy

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

type pendingBreakpoint struct {
	item     BreakpointItem
	resultCh chan BreakpointDecision
}

// BreakpointManager coordinates live request/response pauses with timeout auto-continue and bulk release.
type BreakpointManager struct {
	mu          sync.Mutex
	timeout     time.Duration
	pending     map[string]*pendingBreakpoint
	onHit       func(BreakpointItem)
	onResolved  func(id string)
}

// NewBreakpointManager creates a BreakpointManager with a default auto-continue timeout.
func NewBreakpointManager(timeoutSec int, onHit func(BreakpointItem), onResolved func(id string)) *BreakpointManager {
	if timeoutSec <= 0 {
		timeoutSec = DefaultBreakpointTimeoutSec
	}
	return &BreakpointManager{
		timeout:    time.Duration(timeoutSec) * time.Second,
		pending:    make(map[string]*pendingBreakpoint),
		onHit:      onHit,
		onResolved: onResolved,
	}
}

// SetTimeout updates the timeout in seconds for subsequent breakpoints.
func (m *BreakpointManager) SetTimeout(sec int) {
	if sec <= 0 {
		sec = DefaultBreakpointTimeoutSec
	}
	m.SetTimeoutDuration(time.Duration(sec) * time.Second)
}

// SetTimeoutDuration updates the exact timeout duration (useful for unit tests).
func (m *BreakpointManager) SetTimeoutDuration(d time.Duration) {
	if d <= 0 {
		d = time.Duration(DefaultBreakpointTimeoutSec) * time.Second
	}
	m.mu.Lock()
	m.timeout = d
	m.mu.Unlock()
}

// Pause suspends the current goroutine until resolved by user, timeout, ReleaseAll, or context cancellation.
func (m *BreakpointManager) Pause(ctx context.Context, item BreakpointItem) BreakpointDecision {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	now := time.Now()
	m.mu.Lock()
	timeout := m.timeout
	item.CreatedAt = now.UnixMilli()
	item.TimeoutSec = int(timeout.Seconds())
	if item.TimeoutSec <= 0 {
		item.TimeoutSec = 1
	}
	item.ExpiresAt = now.Add(timeout).UnixMilli()
	pb := &pendingBreakpoint{
		item:     cloneBreakpointItem(item),
		resultCh: make(chan BreakpointDecision, 1),
	}
	m.pending[item.ID] = pb
	onHit := m.onHit
	onResolved := m.onResolved
	m.mu.Unlock()

	if onHit != nil {
		onHit(cloneBreakpointItem(item))
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var dec BreakpointDecision
	select {
	case dec = <-pb.resultCh:
	case <-timer.C:
		dec = BreakpointDecision{
			ID:     item.ID,
			Action: BreakpointActionContinue,
		}
	case <-ctx.Done():
		dec = BreakpointDecision{
			ID:     item.ID,
			Action: BreakpointActionContinue,
		}
	}

	removed := false
	m.mu.Lock()
	if _, exists := m.pending[item.ID]; exists {
		delete(m.pending, item.ID)
		removed = true
	}
	m.mu.Unlock()

	if removed && onResolved != nil {
		onResolved(item.ID)
	}
	if dec.Action == "" {
		dec.Action = BreakpointActionContinue
	}
	return dec
}

// Resolve resumes a single pending breakpoint with the user's decision.
func (m *BreakpointManager) Resolve(dec BreakpointDecision) error {
	if dec.ID == "" {
		return fmt.Errorf("breakpoint id is required")
	}
	if dec.Action != BreakpointActionContinue && dec.Action != BreakpointActionAbort {
		dec.Action = BreakpointActionContinue
	}

	m.mu.Lock()
	pb, ok := m.pending[dec.ID]
	if ok {
		delete(m.pending, dec.ID)
	}
	onResolved := m.onResolved
	m.mu.Unlock()

	if !ok {
		return fmt.Errorf("breakpoint %s not found or already resolved", dec.ID)
	}

	select {
	case pb.resultCh <- dec:
	default:
	}
	if onResolved != nil {
		onResolved(dec.ID)
	}
	return nil
}

// ReleaseAll immediately continues all currently suspended breakpoints.
func (m *BreakpointManager) ReleaseAll() {
	m.mu.Lock()
	items := make([]*pendingBreakpoint, 0, len(m.pending))
	ids := make([]string, 0, len(m.pending))
	for id, pb := range m.pending {
		items = append(items, pb)
		ids = append(ids, id)
		delete(m.pending, id)
	}
	onResolved := m.onResolved
	m.mu.Unlock()

	for i, pb := range items {
		select {
		case pb.resultCh <- BreakpointDecision{ID: ids[i], Action: BreakpointActionContinue}:
		default:
		}
		if onResolved != nil {
			onResolved(ids[i])
		}
	}
}

// Pending returns all currently paused breakpoints sorted by creation time.
func (m *BreakpointManager) Pending() []BreakpointItem {
	m.mu.Lock()
	out := make([]BreakpointItem, 0, len(m.pending))
	for _, pb := range m.pending {
		out = append(out, cloneBreakpointItem(pb.item))
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

// PendingCount returns the current number of paused breakpoints.
func (m *BreakpointManager) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending)
}

func cloneBreakpointItem(in BreakpointItem) BreakpointItem {
	cp := in
	if in.Headers != nil {
		cp.Headers = append([]KeyValue(nil), in.Headers...)
	} else {
		cp.Headers = []KeyValue{}
	}
	return cp
}

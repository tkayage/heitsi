package ingest

import (
	"sync"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
)

// maxFragTotal bounds the declared total-fragment count a multi-packet group may
// claim before the reassembler allocates its per-fragment index array. It mirrors
// jt808.MaxFragTotal (the codec enforces the same cap in ParseMessage) so the
// reassembler never over-allocates even if Add is called directly with forged
// metadata (CR-01 / GW-05 / T-01-13 DoS). 256 * ~1KB fragments dwarfs any real
// JT808 message; a 65535-element index array (~1 MiB) is never allocated.
const maxFragTotal = jt808.MaxFragTotal

// DefaultReassemblyTTL is the lifetime of an incomplete multi-packet group before
// it is evicted (drop-incomplete-on-timeout). ~30s comfortably spans the gap
// between a device's fragment sends without letting a half-delivered group linger
// (GW-05). Incomplete groups older than this are dropped silently — they are
// never emitted.
const DefaultReassemblyTTL = 30 * time.Second

// DefaultReassemblyMaxEntries bounds the number of distinct in-flight fragment
// groups the reassembler will hold. A fragment flood (many distinct
// phone/group/total keys that never complete) cannot grow memory without bound:
// at capacity the OLDEST group is evicted to make room (GW-05 / T-01-13 DoS).
const DefaultReassemblyMaxEntries = 1024

// fragKey identifies one multi-packet group: the terminal phone, the message
// serial group (the WORD that ties a device's fragments together), and the total
// fragment count. Two messages from the same device with different totals are
// distinct groups.
type fragKey struct {
	phone string
	group uint16
	total uint16
}

// partial holds the buffered fragments of one in-flight group. parts is indexed
// by (1-based) fragment index; got counts how many distinct indices have arrived.
// createdAt anchors the TTL.
type partial struct {
	parts     [][]byte
	got       int
	createdAt time.Time
}

// Reassembler buffers multi-packet (JT/T 808 body-attribute bit-13) frames until
// every fragment of a group has arrived, then emits the concatenated body. It is
// bounded in two dimensions so an adversarial fragment flood cannot exhaust
// memory (GW-05 / T-01-13):
//
//   - a max entry count: at capacity, adding a new group evicts the oldest;
//   - a TTL: incomplete groups older than the TTL are evicted (on Sweep, or
//     lazily when their key is touched) and never emitted.
//
// The clock is injected (now func() time.Time) so the TTL is testable without
// real sleeps. All access is guarded by a single mutex; concurrent Add/Sweep
// calls are safe.
type Reassembler struct {
	mu         sync.Mutex
	groups     map[fragKey]*partial
	maxEntries int
	ttl        time.Duration
	now        func() time.Time
}

// NewReassembler constructs a Reassembler with the given bound and TTL. now must
// be non-nil (inject a real or fake clock); maxEntries and ttl fall back to the
// package defaults when non-positive.
func NewReassembler(maxEntries int, ttl time.Duration, now func() time.Time) *Reassembler {
	if maxEntries <= 0 {
		maxEntries = DefaultReassemblyMaxEntries
	}
	if ttl <= 0 {
		ttl = DefaultReassemblyTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Reassembler{
		groups:     make(map[fragKey]*partial),
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        now,
	}
}

// Add buffers one fragment (1-based index of total) for the (phone, group) message
// and returns (completeBody, true) once every fragment has arrived — at which point
// the group's entry is removed. Until then it returns (nil, false).
//
// Safety properties (GW-05 / T-01-13):
//   - A stale group (older than the TTL) whose key is touched again is discarded
//     first, so the late fragment starts a fresh group rather than completing a
//     half-delivered one.
//   - At capacity, the oldest group is evicted before a new one is inserted, so the
//     map size never exceeds maxEntries under a flood.
//   - index/total are bounds-checked; a forged index outside [1,total] is ignored
//     (no slice panic, no emission).
func (r *Reassembler) Add(phone string, group, total, index uint16, body []byte) ([]byte, bool) {
	if total == 0 || total > maxFragTotal || index < 1 || index > total {
		// Forged/degenerate fragment metadata: ignore. Bounding total here (not just
		// index) guarantees make([][]byte, total+1) below can never be sized from a
		// raw attacker-controlled 16-bit count — no over-allocation (CR-01).
		return nil, false
	}
	key := fragKey{phone: phone, group: group, total: total}
	now := r.now()

	r.mu.Lock()
	defer r.mu.Unlock()

	p, ok := r.groups[key]
	// Lazily evict a stale group before reusing its key so a late fragment cannot
	// complete a half-delivered group that should have timed out.
	if ok && now.Sub(p.createdAt) >= r.ttl {
		delete(r.groups, key)
		ok = false
	}
	if !ok {
		// Bound the map: evict the oldest group at capacity before inserting.
		if len(r.groups) >= r.maxEntries {
			r.evictOldestLocked()
		}
		p = &partial{parts: make([][]byte, int(total)+1), createdAt: now}
		r.groups[key] = p
	}

	// Buffer this fragment (copy the slice — the caller's buffer may be reused).
	if p.parts[index] == nil {
		p.got++
	}
	buf := make([]byte, len(body))
	copy(buf, body)
	p.parts[index] = buf

	if p.got < int(total) {
		return nil, false
	}

	// Complete: concatenate fragments 1..total in index order.
	var size int
	for i := 1; i <= int(total); i++ {
		size += len(p.parts[i])
	}
	out := make([]byte, 0, size)
	for i := 1; i <= int(total); i++ {
		out = append(out, p.parts[i]...)
	}
	delete(r.groups, key)
	return out, true
}

// Sweep evicts every incomplete group older than the TTL. It is safe to call
// periodically from a background goroutine; Add also evicts lazily, so Sweep is a
// belt-and-suspenders bound on groups whose keys are never touched again.
func (r *Reassembler) Sweep() {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, p := range r.groups {
		if now.Sub(p.createdAt) >= r.ttl {
			delete(r.groups, k)
		}
	}
}

// Len returns the current number of in-flight groups (for tests / metrics).
func (r *Reassembler) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.groups)
}

// evictOldestLocked removes the group with the earliest createdAt. The caller
// must hold r.mu. Used to bound the map under a flood of distinct groups.
func (r *Reassembler) evictOldestLocked() {
	var oldestKey fragKey
	var oldest time.Time
	first := true
	for k, p := range r.groups {
		if first || p.createdAt.Before(oldest) {
			oldestKey, oldest, first = k, p.createdAt, false
		}
	}
	if !first {
		delete(r.groups, oldestKey)
	}
}

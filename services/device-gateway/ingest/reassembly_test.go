package ingest

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeClock is an injectable, manually-advanced clock so the reassembler's TTL
// eviction is exercised deterministically without real sleeps.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

const reTestPhone = "017026293159"

// TestReassemblyInOrder: fragments 1..N arriving in order concatenate on the
// final fragment, the complete body is returned, and the entry is removed.
func TestReassemblyInOrder(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(8, 30*time.Second, clk.Now)

	part1, part2, part3 := []byte("aaa"), []byte("bbb"), []byte("ccc")

	body, done := r.Add(reTestPhone, 7, 3, 1, part1)
	require.False(t, done)
	require.Nil(t, body)

	body, done = r.Add(reTestPhone, 7, 3, 2, part2)
	require.False(t, done)
	require.Nil(t, body)

	body, done = r.Add(reTestPhone, 7, 3, 3, part3)
	require.True(t, done)
	require.Equal(t, []byte("aaabbbccc"), body)

	// The entry is removed once complete (the map is empty again).
	require.Equal(t, 0, r.Len())
}

// TestReassemblyOutOfOrder: the same fragments arriving out of order reassemble
// to the identical body (indices 1..total ordered, not arrival-ordered).
func TestReassemblyOutOfOrder(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(8, 30*time.Second, clk.Now)

	// Arrive 3, 1, 2.
	body, done := r.Add(reTestPhone, 9, 3, 3, []byte("ccc"))
	require.False(t, done)
	require.Nil(t, body)

	body, done = r.Add(reTestPhone, 9, 3, 1, []byte("aaa"))
	require.False(t, done)
	require.Nil(t, body)

	body, done = r.Add(reTestPhone, 9, 3, 2, []byte("bbb"))
	require.True(t, done)
	require.Equal(t, []byte("aaabbbccc"), body)
	require.Equal(t, 0, r.Len())
}

// TestReassemblyTTLEvict: an incomplete group older than the TTL is evicted on
// the next sweep/access and is never emitted; no panic. A late fragment after
// eviction starts a fresh group (and does not resurrect the dropped one).
func TestReassemblyTTLEvict(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(8, 30*time.Second, clk.Now)

	// Two of three fragments arrive, then time passes beyond the TTL.
	_, done := r.Add(reTestPhone, 11, 3, 1, []byte("aaa"))
	require.False(t, done)
	_, done = r.Add(reTestPhone, 11, 3, 2, []byte("bbb"))
	require.False(t, done)
	require.Equal(t, 1, r.Len())

	clk.Advance(31 * time.Second)
	r.Sweep() // explicit sweep evicts the stale incomplete group
	require.Equal(t, 0, r.Len(), "stale incomplete group evicted at TTL")

	// The final fragment now arrives late: it must NOT complete the dropped group
	// (the earlier parts are gone), so done stays false — no panic, no emission.
	body, done := r.Add(reTestPhone, 11, 3, 3, []byte("ccc"))
	require.False(t, done)
	require.Nil(t, body)
}

// TestReassemblyLazyEvictOnAdd: even without an explicit Sweep, a stale group is
// evicted lazily when its key is touched again, so a flood of partial-then-stale
// groups cannot accumulate.
func TestReassemblyLazyEvictOnAdd(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(8, 30*time.Second, clk.Now)

	_, done := r.Add(reTestPhone, 12, 2, 1, []byte("aaa"))
	require.False(t, done)
	require.Equal(t, 1, r.Len())

	clk.Advance(31 * time.Second)

	// Touching the same (phone, group) after the TTL must treat it as fresh — the
	// stale partial is discarded, this fragment starts a new group (still
	// incomplete, since fragment 2 is what's needed but we resend fragment 1).
	body, done := r.Add(reTestPhone, 12, 2, 1, []byte("AAA"))
	require.False(t, done)
	require.Nil(t, body)

	// Completing it with fragment 2 yields the NEW first fragment, not the stale one.
	body, done = r.Add(reTestPhone, 12, 2, 2, []byte("bbb"))
	require.True(t, done)
	require.Equal(t, []byte("AAAbbb"), body)
}

// TestReassemblyBoundedMap: adding more distinct groups than the max entry count
// keeps the map bounded (oldest entries evicted) — no unbounded growth under a
// fragment flood.
func TestReassemblyBoundedMap(t *testing.T) {
	clk := newFakeClock()
	const max = 4
	r := NewReassembler(max, 30*time.Second, clk.Now)

	// Open 100 distinct incomplete groups (each only fragment 1 of 2). The map
	// must never exceed max entries.
	for g := 0; g < 100; g++ {
		clk.Advance(time.Millisecond) // distinct insertion times for oldest-eviction
		_, done := r.Add(reTestPhone, uint16(g), 2, 1, []byte("x"))
		require.False(t, done)
		require.LessOrEqual(t, r.Len(), max, "map must stay bounded by maxEntries under a flood")
	}
	require.LessOrEqual(t, r.Len(), max)
}

// TestReassemblyRejectsOversizedFragTotal proves CR-01: a fragment whose declared
// total exceeds maxFragTotal (e.g. the 16-bit max 0xFFFF) is rejected outright —
// done stays false and NOTHING is buffered, so the reassembler never allocates a
// per-group index array sized from the attacker-controlled count.
func TestReassemblyRejectsOversizedFragTotal(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(8, 30*time.Second, clk.Now)

	// FragTotal = 65535 with index 1: a single crafted fragment that, unbounded,
	// would force a 65536-element slice-header allocation (~1 MiB) for one frame.
	body, done := r.Add(reTestPhone, 7, 0xFFFF, 1, []byte("x"))
	require.False(t, done, "oversized FragTotal must not complete a group")
	require.Nil(t, body)
	require.Equal(t, 0, r.Len(), "no group buffered — nothing allocated for a forged total")

	// The cap boundary: total == maxFragTotal is accepted; total == maxFragTotal+1 is not.
	_, done = r.Add(reTestPhone, 8, maxFragTotal+1, 1, []byte("x"))
	require.False(t, done)
	require.Equal(t, 0, r.Len(), "just over the cap is rejected, nothing allocated")

	_, done = r.Add(reTestPhone, 9, maxFragTotal, 1, []byte("x"))
	require.False(t, done) // incomplete (1 of maxFragTotal) but accepted into a group
	require.Equal(t, 1, r.Len(), "exactly at the cap is accepted")
}

// TestReassemblyConcurrent: concurrent Add calls do not race or panic (the map is
// mutex-guarded). Run under -race to catch data races.
func TestReassemblyConcurrent(t *testing.T) {
	clk := newFakeClock()
	r := NewReassembler(64, 30*time.Second, clk.Now)

	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(group uint16) {
			defer wg.Done()
			r.Add(reTestPhone, group, 2, 1, []byte("a"))
			r.Add(reTestPhone, group, 2, 2, []byte("b"))
		}(uint16(g))
	}
	wg.Wait()
	// All groups completed and were removed.
	require.Equal(t, 0, r.Len())
}

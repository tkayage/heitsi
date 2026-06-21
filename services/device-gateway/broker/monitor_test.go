package broker

import "testing"

// These tests cover the alert-CLASSIFICATION decision in isolation (no live DB,
// no container): alertFor is a pure function mapping a probe result
// (active, wal_status) to an Alert verdict. The ticker (Monitor.Run) calls it
// with the row returned by GetReplicationSlotStatus; keeping the decision pure
// makes the four CDC-04 boundaries unit-testable without Postgres.
//
// Boundaries (RESEARCH Pitfall 3, lines 311-315):
//   - active=true  + reserved   → healthy, no alert.
//   - active=false               → connector down (slot not being consumed).
//   - wal_status=unreserved      → approaching the max_slot_wal_keep_size cap.
//   - wal_status=lost            → slot INVALIDATED (data-loss boundary breached) — high severity.

func TestAlertFor_HealthyNoAlert(t *testing.T) {
	a := alertFor(true, "reserved")
	if a.Alert {
		t.Fatalf("active=true wal_status=reserved must NOT alert; got %+v", a)
	}
	if a.Severity != SeverityNone {
		t.Fatalf("healthy slot severity = %q, want %q", a.Severity, SeverityNone)
	}
}

func TestAlertFor_InactiveConnectorDown(t *testing.T) {
	a := alertFor(false, "reserved")
	if !a.Alert {
		t.Fatalf("active=false must alert (connector down); got %+v", a)
	}
	if a.Severity != SeverityWarn {
		t.Fatalf("connector-down severity = %q, want %q", a.Severity, SeverityWarn)
	}
}

func TestAlertFor_UnreservedApproachingCap(t *testing.T) {
	a := alertFor(true, "unreserved")
	if !a.Alert {
		t.Fatalf("wal_status=unreserved must alert (approaching cap); got %+v", a)
	}
	if a.Severity != SeverityWarn {
		t.Fatalf("unreserved severity = %q, want %q", a.Severity, SeverityWarn)
	}
}

func TestAlertFor_LostHighSeverity(t *testing.T) {
	a := alertFor(true, "lost")
	if !a.Alert {
		t.Fatalf("wal_status=lost must alert (slot invalidated); got %+v", a)
	}
	if a.Severity != SeverityHigh {
		t.Fatalf("lost severity = %q, want %q (data-loss boundary breached)", a.Severity, SeverityHigh)
	}
	if !a.SlotInvalidated {
		t.Fatalf("wal_status=lost must set SlotInvalidated=true; got %+v", a)
	}
}

// An inactive slot that is ALSO lost is still high severity (the worse of the two
// conditions wins) — guards against the order of checks masking invalidation.
func TestAlertFor_InactiveAndLost(t *testing.T) {
	a := alertFor(false, "lost")
	if a.Severity != SeverityHigh || !a.SlotInvalidated {
		t.Fatalf("active=false + lost must be high-severity invalidated; got %+v", a)
	}
}

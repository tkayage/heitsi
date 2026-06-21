// Package subscription is the entitlement-check substrate (SUB-01..04). It exposes
// a qtx-scoped Service whose methods run on the CALLER's WithTenant tx — never their
// own tx and never a process-wide cache keyed without a tenant (RESEARCH Pitfall 5 /
// threat T-05-08). Every entitlement decision is read per request inside the tenant's
// transaction, so FORCE ROW LEVEL SECURITY on read_model.tenant_subscription is the
// sole tenant gate and a stale or cross-tenant answer is structurally impossible.
//
// Consumed by Notifications (the volume limit, 05-03), the BFFs (feature gating,
// 05-04), and the thin GET /entitlements HTTP endpoint (api/subscription_handler.go).
package subscription

import (
	"context"
	"errors"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Feature names gated by Check. These mirror the boolean columns on
// read_model.subscription_plan (migration 00016). A caller passes one of these to
// Check; an unknown feature name returns false (deny-by-default — a typo never
// silently grants access).
const (
	FeatureGPSTracking   = "gps_tracking"
	FeatureAIAlerts      = "ai_alerts"
	FeatureNotifications = "notifications"
	FeatureVideo         = "video"
	FeatureAPIAccess     = "api_access"
)

// Service is the stateless entitlement-check lib. All state lives in the caller's
// qtx / DB; the Service holds no per-tenant cache (Pitfall 5).
type Service struct{}

// NewService builds a Service (stateless).
func NewService() *Service { return &Service{} }

// Entitlements is the resolved feature + limit set for a tenant's active plan. It is
// the value GET /entitlements returns and the shape Check/limit checks read from.
type Entitlements struct {
	PlanCode                 string `json:"plan_code"`
	DisplayName              string `json:"display_name"`
	Status                   string `json:"status"`
	GPSTracking              bool   `json:"gps_tracking"`
	AIAlerts                 bool   `json:"ai_alerts"`
	Notifications            bool   `json:"notifications"`
	Video                    bool   `json:"video"`
	APIAccess                bool   `json:"api_access"`
	MaxVehicles              *int32 `json:"max_vehicles"`
	MaxDevices               *int32 `json:"max_devices"`
	RetentionDays            *int32 `json:"retention_days"`
	NotificationVolumeLimit  *int32 `json:"notification_volume_limit"`
	NotificationVolumeWindow string `json:"notification_volume_window"`
}

// GetEntitlements reads the calling tenant's active subscription joined to its plan
// on the supplied tenant-scoped qtx (SUB-01). FORCE RLS scopes the tenant_subscription
// row to the caller's tenant — the query carries no explicit tenant filter. A tenant
// with no active subscription gets a zero-value (all-false, nil-limit) Entitlements and
// ok=false, so a caller can distinguish "no plan" from "plan denies feature". The
// tenantID arg is accepted for symmetry with the alert lib convention and to make the
// tenant-scoping intent explicit at the call site, even though RLS (not the arg) gates.
func (s *Service) GetEntitlements(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID) (Entitlements, bool, error) {
	row, err := qtx.GetTenantEntitlements(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Entitlements{}, false, nil
		}
		return Entitlements{}, false, err
	}
	return Entitlements{
		PlanCode:                 row.PlanCode,
		DisplayName:              row.DisplayName,
		Status:                   row.Status,
		GPSTracking:              row.GpsTracking,
		AIAlerts:                 row.AiAlerts,
		Notifications:            row.Notifications,
		Video:                    row.Video,
		APIAccess:                row.ApiAccess,
		MaxVehicles:              row.MaxVehicles,
		MaxDevices:               row.MaxDevices,
		RetentionDays:            row.RetentionDays,
		NotificationVolumeLimit:  row.NotificationVolumeLimit,
		NotificationVolumeWindow: row.NotificationVolumeWindow,
	}, true, nil
}

// Check returns true only when the calling tenant's active plan grants the named
// feature (SUB-02). It is the SINGLE gate every caller consults — the notification
// volume path (05-03) and the BFFs (05-04) call it on their request tx (T-05-09). A
// tenant with no active subscription, or an unknown feature name, returns false
// (deny-by-default). It runs on the caller's qtx so the read commits in the SAME
// WithTenant tx (no cross-tenant cache, Pitfall 5).
func (s *Service) Check(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID, feature string) (bool, error) {
	ent, ok, err := s.GetEntitlements(ctx, qtx, tenantID)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	switch feature {
	case FeatureGPSTracking:
		return ent.GPSTracking, nil
	case FeatureAIAlerts:
		return ent.AIAlerts, nil
	case FeatureNotifications:
		return ent.Notifications, nil
	case FeatureVideo:
		return ent.Video, nil
	case FeatureAPIAccess:
		return ent.APIAccess, nil
	default:
		// Unknown feature ⇒ deny (a typo must never silently grant).
		return false, nil
	}
}

// OverVehicleLimit reports whether the supplied current vehicle count is at or over
// the calling tenant's plan max_vehicles limit (SUB-03). A NULL limit means unlimited
// (never over). A tenant with no active subscription is treated as over-limit (a
// missing plan grants nothing). Runs on the caller's qtx.
func (s *Service) OverVehicleLimit(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID, currentCount int64) (bool, error) {
	ent, ok, err := s.GetEntitlements(ctx, qtx, tenantID)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	return overLimit(ent.MaxVehicles, currentCount), nil
}

// OverDeviceLimit reports whether the supplied current device count is at or over the
// calling tenant's plan max_devices limit (SUB-03). NULL limit ⇒ unlimited; no plan ⇒
// over-limit. Runs on the caller's qtx.
func (s *Service) OverDeviceLimit(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID, currentCount int64) (bool, error) {
	ent, ok, err := s.GetEntitlements(ctx, qtx, tenantID)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	return overLimit(ent.MaxDevices, currentCount), nil
}

// OverNotificationLimit reports whether the calling tenant has reached or exceeded its
// plan's notification volume cap within the plan's window (SUB-03). It reads the plan's
// limit + window, computes the window start in Go, counts the tenant's
// notification_request rows since then (FORCE-RLS scoped), and compares. A NULL limit
// means unlimited (never over). A tenant with no active subscription is over-limit (no
// plan ⇒ no allowance). Consumed by the notification consumer (05-03) on its request tx
// so the count and the gate share one WithTenant tx (Pitfall 5 — no cross-tenant cache).
func (s *Service) OverNotificationLimit(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID) (bool, error) {
	ent, ok, err := s.GetEntitlements(ctx, qtx, tenantID)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	if ent.NotificationVolumeLimit == nil {
		return false, nil // unlimited
	}
	since := windowStart(ent.NotificationVolumeWindow, time.Now().UTC())
	count, err := qtx.CountNotificationsSince(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return false, err
	}
	return count >= int64(*ent.NotificationVolumeLimit), nil
}

// overLimit is the shared at-or-over comparison: a nil limit is unlimited (never over);
// otherwise current >= limit is over (the limit is the inclusive ceiling).
func overLimit(limit *int32, current int64) bool {
	if limit == nil {
		return false
	}
	return current >= int64(*limit)
}

// windowStart maps a plan window unit to the start of the current window relative to
// now. An unrecognized unit falls back to a 24h day window (conservative — never an
// unbounded all-time count).
func windowStart(window string, now time.Time) time.Time {
	switch window {
	case "minute":
		return now.Add(-time.Minute)
	case "hour":
		return now.Add(-time.Hour)
	case "month":
		return now.AddDate(0, -1, 0)
	case "day":
		fallthrough
	default:
		return now.Add(-24 * time.Hour)
	}
}

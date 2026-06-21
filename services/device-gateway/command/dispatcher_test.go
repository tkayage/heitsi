package command

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// cmdHarness boots Postgres, migrates, and seeds a tenant+device so the
// command-claim / dispatch / correlation integration tests have a real
// gateway.device_command surface to exercise. gateway.device_command is NOT under
// RLS (D-09) so the claim/update queries carry tenant_id explicitly; we still use a
// non-owner app pool for the effect path to mirror deployment. NATS is not needed —
// these tests drive the claim/correlate SQL directly through WithTenant.
type cmdHarness struct {
	ctx       context.Context
	adminPool *pgxpool.Pool
	appPool   *pgxpool.Pool
	tenantID  uuid.UUID
	deviceID  uuid.UUID
	vehicleID uuid.UUID
}

func newCmdHarness(t *testing.T) *cmdHarness {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed command test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	t.Cleanup(adminPool.Close)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tenantID := uuid.Must(uuid.NewV7())
	vehicleID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "t")
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.vehicles (id, tenant_id) VALUES ($1, $2)", vehicleID, tenantID)
	require.NoError(t, err)
	// serial is the JT808 terminal phone: an even-length decimal BCD string (the
	// dispatcher encodes a platform→device frame addressed to it). Derive a unique
	// 12-digit numeric serial from the device id so concurrent harnesses don't collide.
	serial := numericSerial(deviceID)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)",
		deviceID, tenantID, vehicleID, serial)
	require.NoError(t, err)

	return &cmdHarness{
		ctx: ctx, adminPool: adminPool, appPool: appPool,
		tenantID: tenantID, deviceID: deviceID, vehicleID: vehicleID,
	}
}

func pgUUID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

// numericSerial derives a unique even-length decimal (BCD-valid) terminal phone from
// a device id, so the dispatcher's platform→device frame encode (encodeBCDPhone) does
// not reject the serial as non-BCD.
func numericSerial(id uuid.UUID) string {
	b := id[:6] // 6 bytes → 12 decimal digits
	var sb strings.Builder
	for _, x := range b {
		sb.WriteString(twoDigits(x))
	}
	return sb.String()
}

func twoDigits(x byte) string {
	const d = "0123456789"
	return string([]byte{d[(int(x)/10)%10], d[int(x)%10]})
}

// seedCommand inserts a pending device_command for the harness tenant/device with the
// given command_type and expires_at, returning its id (== correlation_id).
func (h *cmdHarness) seedCommand(t *testing.T, commandType string, expiresAt time.Time) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).InsertDeviceCommand(h.ctx, sqlc.InsertDeviceCommandParams{
			ID:             pgUUID(id),
			TenantID:       pgUUID(h.tenantID),
			DeviceID:       pgUUID(h.deviceID),
			VehicleID:      pgUUID(h.vehicleID),
			CommandType:    commandType,
			CommandPayload: []byte(`{}`),
			ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
			CorrelationID:  pgUUID(id),
		})
	})
	require.NoError(t, err)
	return id
}

// commandStatus reads the current status of a command (tenant-scoped).
func (h *cmdHarness) commandStatus(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var status string
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		row, gerr := sqlc.New(tx).GetDeviceCommand(h.ctx, sqlc.GetDeviceCommandParams{
			TenantID: pgUUID(h.tenantID),
			ID:       pgUUID(id),
		})
		if gerr != nil {
			return gerr
		}
		status = row.Status
		return nil
	})
	require.NoError(t, err)
	return status
}

// TestNoDoubleDispatch (CMD-02): two concurrent claimers race the same pending
// command; exactly ONE Claim wins (returns claimed=true), the other gets
// claimed=false (the guarded UPDATE matched 0 rows once status flipped to
// 'dispatching'). This is the no-double-dispatch proof — only one replica/redelivery
// ever writes the device frame.
func TestNoDoubleDispatch(t *testing.T) {
	h := newCmdHarness(t)
	id := h.seedCommand(t, "engine_cut", time.Now().Add(time.Hour))

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		wins    int
		results = make([]bool, 2)
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var claimed bool
			_ = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
				_, ok, cerr := Claim(h.ctx, sqlc.New(tx), h.tenantID, id)
				if cerr != nil {
					return cerr
				}
				claimed = ok
				return nil
			})
			mu.Lock()
			results[idx] = claimed
			if claimed {
				wins++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	require.Equal(t, 1, wins, "exactly one claimer must win (no double-dispatch)")
	require.Equal(t, "dispatching", h.commandStatus(t, id))
}

// TestExpiredCommandSkipped (CMD-02, Pitfall 6): a command whose expires_at is in the
// past claims 0 rows even though status='pending' — it is never dispatched.
func TestExpiredCommandSkipped(t *testing.T) {
	h := newCmdHarness(t)
	id := h.seedCommand(t, "engine_cut", time.Now().Add(-time.Minute))

	var claimed bool
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		_, ok, cerr := Claim(h.ctx, sqlc.New(tx), h.tenantID, id)
		if cerr != nil {
			return cerr
		}
		claimed = ok
		return nil
	})
	require.NoError(t, err)
	require.False(t, claimed, "an expired command must not be claimable")
	require.Equal(t, "pending", h.commandStatus(t, id))
}

// TestCommandClaimTenantScoped (D-09): the claim carries tenant_id explicitly (gateway
// tables have no RLS backstop). A claim with the WRONG tenant_id returns 0 rows even
// though the command exists for the real tenant.
func TestCommandClaimTenantScoped(t *testing.T) {
	h := newCmdHarness(t)
	id := h.seedCommand(t, "engine_cut", time.Now().Add(time.Hour))
	wrongTenant := uuid.Must(uuid.NewV7())

	var claimed bool
	// Run under the WRONG tenant's GUC; the explicit tenant_id predicate is the gate.
	err := sharedconfig.WithTenant(h.ctx, h.appPool, wrongTenant, func(tx pgx.Tx) error {
		_, ok, cerr := Claim(h.ctx, sqlc.New(tx), wrongTenant, id)
		if cerr != nil {
			return cerr
		}
		claimed = ok
		return nil
	})
	require.NoError(t, err)
	require.False(t, claimed, "a claim with the wrong tenant_id must not match")
	require.Equal(t, "pending", h.commandStatus(t, id))
}

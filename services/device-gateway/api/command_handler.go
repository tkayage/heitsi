package api

import (
	"encoding/json"
	"net/http"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// commandTTL bounds how long a freshly-written command stays dispatchable. After it the
// claim query's `expires_at > now()` predicate skips the row (Pitfall 6 — an expired
// command is never written to the wire).
const commandTTL = 5 * time.Minute

// maxCommandPayloadBytes caps the decoded command_payload size (V5 DoS guard) so an
// admin cannot persist an unbounded jsonb blob.
const maxCommandPayloadBytes = 64 * 1024

// allowedCommandTypes is the server-side allow-list of command_type values (V5/T-05-04).
// An unknown type is rejected with 400 — the API never persists an arbitrary type. video*
// commands are accepted but written as SKELETON rows only (the dispatcher no-ops the
// media path, CMD-04).
var allowedCommandTypes = map[string]bool{
	"engine_cut":     true,
	"engine_restore": true,
	"locate":         true,
	"reboot":         true,
	"set_interval":   true,
	"video_start":    true,
	"video_stop":     true,
	"video_playback": true,
	"video_download": true,
}

// createCommandRequest is the admin command-write body. command_payload is optional
// arbitrary jsonb carried verbatim onto the device_command row.
type createCommandRequest struct {
	CommandType    string          `json:"command_type"`
	CommandPayload json.RawMessage `json:"command_payload"`
}

// CreateCommand serves POST /devices/{id}/commands (CMD-01, admin-gated via the route
// group's RequireRole("admin")). It persists a gateway.device_command row
// (status='pending', expires_at=now+TTL) AND a gateway.outbox_event row carrying the
// device.command.created envelope in ONE WithTenant tx — Debezium captures the outbox
// INSERT and the in-gateway dispatcher claims + dispatches the command (CDC spine, no
// post-commit Go publish). The command id is minted as a UUIDv7 and is ALSO the
// correlation_id (one identity for the command and its eventual response).
//
// Validation (V5): TenantFromContext (→403), uuid.Parse of the device id (→400, never
// interpolated), command_type against the server-side allow-list (→400), and a
// command_payload size cap (→400). The outbox subject is ALWAYS the allow-list
// device.command.created value, NEVER minted from request data (T-05-03).
func (h *HandlerConfig) CreateCommand(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device id"})
		return
	}

	// Bound the request body before decoding (V5): cap at the payload limit plus a
	// small allowance for the surrounding JSON envelope.
	r.Body = http.MaxBytesReader(w, r.Body, maxCommandPayloadBytes+1024)
	var req createCommandRequest
	if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !allowedCommandTypes[req.CommandType] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown command_type"})
		return
	}
	if len(req.CommandPayload) > maxCommandPayloadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "command_payload too large"})
		return
	}
	payload := req.CommandPayload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}

	cmdID, err := uuid.NewV7()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	now := time.Now().UTC()

	werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := q.InsertDeviceCommand(r.Context(), sqlc.InsertDeviceCommandParams{
			ID:             pgUUID(cmdID),
			TenantID:       pgUUID(tenantID),
			DeviceID:       pgUUID(deviceID),
			VehicleID:      pgtype.UUID{}, // resolved by the dispatcher if needed
			CommandType:    req.CommandType,
			CommandPayload: payload,
			RequestedBy:    pgtype.UUID{}, // user identity arrives with the OIDC seam (05-04)
			ExpiresAt:      pgtype.Timestamptz{Time: now.Add(commandTTL), Valid: true},
			CorrelationID:  pgUUID(cmdID),
		}); err != nil {
			return err
		}
		ob, berr := ingest.BuildCommandOutboxParams(tenantID, deviceID, cmdID, nil, req.CommandType, now)
		if berr != nil {
			return berr
		}
		return q.InsertOutboxEvent(r.Context(), ob)
	})
	if werr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		"id":             cmdID.String(),
		"correlation_id": cmdID.String(),
		"status":         "pending",
	})
}

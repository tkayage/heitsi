// Package device is the gateway's device domain: the entity, the sqlc-backed
// repository, and the service that owns validation and ID minting. It follows
// the flat domain-package contract (D-13): entity.go / repository.go /
// service.go, with HTTP handlers living in api/ rather than here.
package device

import (
	"time"

	"github.com/google/uuid"
)

// Device is the domain representation of a gateway.devices row. It carries
// tenant_id as a first-class field (TEN-01) and uses plain json tags only —
// schema lives in goose migrations, not struct tags (no GORM).
type Device struct {
	ID        uuid.UUID  `json:"id"`
	TenantID  uuid.UUID  `json:"tenant_id"`
	VehicleID *uuid.UUID `json:"vehicle_id,omitempty"`
	Serial    string     `json:"serial"`
	CreatedAt time.Time  `json:"created_at"`
}

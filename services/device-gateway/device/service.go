package device

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// Sentinel errors returned by the device service. Handlers map these to HTTP
// status codes; callers compare with errors.Is.
var (
	// ErrInvalidSerial is returned when a device serial is empty/blank.
	ErrInvalidSerial = errors.New("device: serial must not be empty")
	// ErrInvalidTenant is returned when no tenant context is supplied.
	ErrInvalidTenant = errors.New("device: tenant id is required")
)

// Service owns device business rules: validation and ID minting live here, not
// in the repository or the handler (D-13). It depends only on the Repository.
type Service struct {
	repo *Repository
}

// NewService builds a Service over a Repository.
func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// Register creates a device for tenantID with the given serial, minting a fresh
// UUIDv7 primary key (D-06 — never uuid.New()/v4). Validation happens here.
func (s *Service) Register(ctx context.Context, tenantID uuid.UUID, serial string) (Device, error) {
	if tenantID == uuid.Nil {
		return Device{}, ErrInvalidTenant
	}
	if strings.TrimSpace(serial) == "" {
		return Device{}, ErrInvalidSerial
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Device{}, err
	}
	return s.repo.Create(ctx, tenantID, id, serial)
}

// GetBySerial resolves a device by its serial within tenantID.
func (s *Service) GetBySerial(ctx context.Context, tenantID uuid.UUID, serial string) (Device, error) {
	if tenantID == uuid.Nil {
		return Device{}, ErrInvalidTenant
	}
	return s.repo.GetBySerial(ctx, tenantID, serial)
}

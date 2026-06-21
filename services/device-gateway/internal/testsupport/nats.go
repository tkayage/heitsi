package testsupport

import (
	"context"
	"testing"

	"github.com/testcontainers/testcontainers-go/modules/nats"
)

// StartNATS boots an ephemeral NATS 2.11 server with JetStream enabled (the
// module turns JetStream on by default — the `-js` flag is part of the image's
// default command), registers cleanup, and returns the client connection URL
// (nats://host:port).
//
// It mirrors StartPostgres exactly: t.Helper(), a t.Skip under -short so the
// quick suite needs no Docker, and a t.Cleanup that terminates the container.
// The "deliver twice = one effect" CDC-05 proof needs a real broker so genuine
// JetStream redelivery is exercised (RESEARCH §Don't Hand-Roll), not a mock.
//
// The module version (testcontainers-go/modules/nats v0.43.0) is pinned to match
// the installed core testcontainers-go v0.43.0 — a version skew makes the
// ContainerCustomizer types conflict and breaks the build (RESEARCH Pitfall 6).
func StartNATS(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed NATS harness in -short mode")
	}

	ctx := context.Background()

	container, err := nats.Run(ctx, "nats:2.11")
	if err != nil {
		t.Fatalf("start nats container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate nats container: %v", err)
		}
	})

	url, err := container.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("nats connection string: %v", err)
	}
	return url
}

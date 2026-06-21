package broker

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// TestProvisionIdempotent boots a real nats:2.11 (-js) container and asserts the
// provisioner is idempotent: EnsureStream twice against the same server returns no
// error the second time and leaves the HEITSI_EVENTS stream converged with the
// expected subjects (CDC-01 infra). It mirrors the testsupport postgres harness
// (generic testcontainers container) and is skipped in -short mode so the quick
// suite needs no Docker.
func TestProvisionIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed NATS provisioner test in -short mode")
	}
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "nats:2.11",
			Cmd:          []string{"-js"},
			ExposedPorts: []string{"4222/tcp"},
			WaitingFor: wait.ForLog("Server is ready").
				WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start nats container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate nats container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "4222/tcp")
	require.NoError(t, err)
	url := fmt.Sprintf("nats://%s:%s", host, port.Port())

	nc, err := nats.Connect(url)
	require.NoError(t, err)
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	require.NoError(t, err)

	p := New(js, nil)

	// First provision creates the stream.
	require.NoError(t, p.EnsureStream(ctx))
	// Second provision is a no-op convergence — MUST NOT error (idempotency).
	require.NoError(t, p.EnsureStream(ctx))

	// The business stream exists with the expected subjects.
	st, err := js.Stream(ctx, streamName)
	require.NoError(t, err)
	info, err := st.Info(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, streamSubjects, info.Config.Subjects)
	require.Equal(t, jetstream.LimitsPolicy, info.Config.Retention)

	// The CDC control stream exists capturing Debezium's internal heartbeat subject
	// (debug debezium-heartbeat-503: without it the sink 503s on the first
	// heartbeat tick). The business stream must NOT capture control traffic.
	ctl, err := js.Stream(ctx, controlStreamName)
	require.NoError(t, err)
	ctlInfo, err := ctl.Info(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, controlStreamSubjects, ctlInfo.Config.Subjects)
	require.NotContains(t, info.Config.Subjects, "__debezium-heartbeat.>",
		"business stream must not capture CDC control traffic")
}

// TestProvisionConnectError asserts Provision surfaces a connect error (no panic)
// for an unreachable NATS URL. This needs no container and runs in -short mode.
func TestProvisionConnectError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Point at a closed port with no retry so Connect fails fast.
	err := Provision(ctx, "nats://127.0.0.1:1", nil)
	require.Error(t, err)
}

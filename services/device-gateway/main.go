package main

import (
	"fmt"
	"os"
)

// main is the device-gateway composition-root skeleton. Phase 0 stands up only
// config loading; the pgxpool, logger wiring, router, and JT808 ingest path are
// filled by later plans/phases. It exists so `go build ./...` succeeds across the
// workspace and so the module has a real entrypoint to grow from.
func main() {
	cfg := MustLoadConfig()
	fmt.Fprintf(os.Stdout, "device-gateway starting on port %s (log_level=%s)\n", cfg.Port, cfg.LogLevel)
}

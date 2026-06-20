# Multi-stage build for the device-gateway service (CLAUDE.md: Docker multi-stage,
# distroless/static runtime). The build context is the REPOSITORY ROOT, because
# device-gateway is one module in a go.work workspace and depends on the local
# packages/shared-* modules:
#
#   docker build -f services/device-gateway/Dockerfile -t heitsi/device-gateway .
#
# ---- builder ----------------------------------------------------------------
FROM golang:1.26 AS builder

WORKDIR /src

# Copy the workspace file and every module's go.mod/go.sum first so dependency
# resolution is cached independently of source changes.
COPY go.work ./
COPY packages/shared-config/go.mod packages/shared-config/go.sum ./packages/shared-config/
COPY packages/shared-events/go.mod ./packages/shared-events/
COPY packages/shared-logger/go.mod ./packages/shared-logger/
COPY services/device-gateway/go.mod services/device-gateway/go.sum ./services/device-gateway/

# Pre-download module dependencies (workspace-aware). No `|| true` — a genuine
# dependency-resolution failure (bad go.mod, unreachable proxy, checksum mismatch)
# MUST fail the build here, not surface confusingly later in `go build` (WR-06).
RUN go mod download all

# Copy the full source tree (workspace modules) and build a static binary.
COPY packages ./packages
COPY services ./services

# CGO disabled → a fully static binary that runs on distroless/static.
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" \
    -o /out/device-gateway \
    github.com/heitsi/heitsi/services/device-gateway

# ---- runtime ----------------------------------------------------------------
# distroless/static: no shell, no package manager — minimal attack surface
# (threat T-00-SC). :nonroot runs as an unprivileged user.
FROM gcr.io/distroless/static:nonroot

COPY --from=builder /out/device-gateway /usr/local/bin/device-gateway

# Documented default; the service reads PORT/LOG_LEVEL/DATABASE_URL from the env.
EXPOSE 8080

USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/device-gateway"]

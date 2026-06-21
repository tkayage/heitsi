-- 00014_alert_sweep_grants.sql
--
-- Plan 04-04 (ALR-04 / ALR-05): the alert OfflineSweeper runs as the non-owner
-- heitsi_app role (the same effect pool as the alert consumer, so FORCE RLS polices
-- every read_model.alert write). Its absence-of-event detections perform the ONE
-- sanctioned tenant-UNSCOPED scan over the gateway liveness/status substrate —
-- exactly the SweepStale exception (threat T-04-16, accepted): the scan reads ONLY
-- liveness/status columns, never tenant-private payload, and every per-device alert
-- WRITE is tenant-scoped via WithTenant on the FORCE-RLS read_model.alert table.
--
-- For that scan to run, heitsi_app needs read-only SELECT on the two gateway tables
-- the sweeper pins as its source:
--   * gateway.device_latest_state  — last_seen_at liveness (ScanOfflineDevices)
--   * gateway.device_status_event  — gps_status / network_status (ScanGpsNetworkLost)
--
-- This mirrors migration 00009's scoped debezium grants (SELECT on specific gateway
-- tables only). It is SELECT-only and table-scoped: heitsi_app gets NO write access
-- to the gateway write-path and NO access to any other gateway table. The gateway
-- schema is tenant_id-scoping only (no RLS), so this read crosses tenants — that is
-- the deliberate, documented maintenance-scan exception.

-- +goose Up
GRANT SELECT ON gateway.device_latest_state TO heitsi_app;
GRANT SELECT ON gateway.device_status_event TO heitsi_app;

-- +goose Down
REVOKE SELECT ON gateway.device_latest_state FROM heitsi_app;
REVOKE SELECT ON gateway.device_status_event FROM heitsi_app;

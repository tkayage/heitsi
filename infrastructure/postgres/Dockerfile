# heitsi gateway/read-model Postgres image.
#
# Built from the official postgres:16 image with the pg_partman 5.x extension
# installed (D-08: declarative partition maintenance for the high-volume
# device_raw_message / device_position_event tables). The image runs with
# wal_level=logical (set via command args in docker-compose / testcontainers)
# for forward-compat with Phase-3 Debezium logical replication.
FROM postgres:16

# pg_partman 5.x. The Debian "postgresql-16-partman" package tracks the 5.x line
# on bookworm; install it plus build deps cleanups in one layer.
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        postgresql-16-partman; \
    rm -rf /var/lib/apt/lists/*

# First-boot init scripts: create the partman schema, the extension, and the
# non-owner application role used by RLS/isolation tests.
COPY init/ /docker-entrypoint-initdb.d/

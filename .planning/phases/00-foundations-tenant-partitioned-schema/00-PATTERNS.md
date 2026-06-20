# Phase 0: Foundations + Tenant/Partitioned Schema - Pattern Map

**Mapped:** 2026-06-20
**Files analyzed:** 18 planned (service-template + shared packages + migrations + tests)
**Analogs found:** 13 / 18 (5 have no pakacha analog — goose migrations, sqlc layer, pgxpool, testcontainers tests, shared event envelope)

> **CRITICAL — greenfield + external structural analog.** The heitsi repo has NO Go code. Per
> CONTEXT.md D-11/D-12/D-13, the authoritative STRUCTURAL analog is the external reference project
> `/home/tonny/pakacha_backend`. Every analog path below points THERE. Adopt pakacha's **structure
> only** — its `HandlerConfig` wiring, flat domain-package triad, `api/` transport separation. Do
> NOT carry its libraries: pakacha uses **zerolog + GORM + julienschmidt/httprouter + spf13/viper**;
> heitsi's locked stack is **slog + pgx/sqlc + Chi v5 + caarlos0/env**. Each assignment below states
> the REQUIRED TRANSLATION from pakacha's dep to heitsi's locked one.

---

## File Classification

| Planned heitsi File | Role | Data Flow | Closest pakacha Analog | Match Quality |
|---------------------|------|-----------|------------------------|---------------|
| `services/<name>/main.go` | composition-root | request-response | `/home/tonny/pakacha_backend/main.go` | structural-exact (translate deps) |
| `services/<name>/config.go` | config | — | `/home/tonny/pakacha_backend/config.go` | role-match (viper→caarlos0/env) |
| `services/<name>/api/routes.go` | route + wiring | request-response | `/home/tonny/pakacha_backend/api/routes.go` | structural-exact (httprouter→Chi) |
| `services/<name>/api/middleware.go` | middleware | request-response | `/home/tonny/pakacha_backend/api/middleware.go` | structural-match (auth/role→corr-id+tenant) |
| `services/<name>/api/health_handler.go` | controller | request-response | `/home/tonny/pakacha_backend/api/routes.go` L182-192 (`HealthCheck`) | partial (add `/ready` + pgx ping) |
| `services/<name>/api/<domain>_handler.go` | controller | CRUD | `/home/tonny/pakacha_backend/api/user_handler.go` | structural-exact (httprouter→Chi) |
| `services/<name>/<domain>/entity.go` | model | — | `/home/tonny/pakacha_backend/user/entity.go` | role-match (GORM tags→plain struct) |
| `services/<name>/<domain>/repository.go` | repository | CRUD | `/home/tonny/pakacha_backend/user/repository.go` | role-match (GORM→sqlc wrapper) |
| `services/<name>/<domain>/service.go` | service | CRUD | `/home/tonny/pakacha_backend/user/service.go` | structural-exact (deps-clean already) |
| `services/<name>/db/pool.go` | utility | — | `main.go` L290-311 (`setupDatabase`) | role-match (gorm.Open→pgxpool.New) |
| `services/<name>/db/migrate.go` | utility | batch | `main.go` L313-355 (`runMigrations`) | role-match (AutoMigrate→goose) |
| `services/<name>/db/seed.go` | utility | batch | `/home/tonny/pakacha_backend/db/seed.go` | role-match (GORM→sqlc/SQL) |
| `packages/shared-logger/*.go` | utility | — | `/home/tonny/pakacha_backend/pkg/logger/logger.go` | role-match (zerolog→slog) |
| `packages/shared-config/*.go` | config | — | `/home/tonny/pakacha_backend/config.go` | role-match (viper→caarlos0/env) |
| `services/<name>/migrations/*.sql` | migration | — | — (no analog; goose plain-SQL) | NO ANALOG |
| `services/<name>/queries/*.sql` + `db/sqlc/` | repository | CRUD | — (no analog; sqlc codegen) | NO ANALOG |
| `packages/shared-events/envelope.go` | model | event-driven | — (no analog; new contract) | NO ANALOG |
| `services/<name>/.../isolation_test.go` | test | — | — (no analog; testcontainers) | NO ANALOG |

> `<name>` = the gateway service per RESEARCH (the natural owner of gateway-DB migrations + TEN-05
> test). `http_utils` (`pkg/http_utils/http_utils.go`) is a strong analog for a `packages/shared-http`
> response helper if the planner chooses to create one — see Shared Patterns.

---

## Pattern Assignments

### `services/<name>/main.go` (composition-root, request-response)

**Analog:** `/home/tonny/pakacha_backend/main.go`

**Composition-root pattern to ADOPT** (the shape — repos → services → `HandlerConfig` → serve),
lines 64-86 + 257-287:
```go
// Initialize repositories  (pakacha main.go L64-72)
categoryRepo := category.NewRepository(db)
userRepo := user.NewRepository(db)
// Initialize services      (L75-82)
categoryService := category.NewService(categoryRepo)
userService := user.NewService(userRepo)
// Wire into HandlerConfig + serve  (L257-287)
router := api.Handler(&api.HandlerConfig{
    LoggerService:   loggerService,
    UserService:     userService,
    // ...
})
loggerService.Fatal(ctx, http.ListenAndServe(":"+port, router))
```

**REQUIRED TRANSLATIONS (do NOT copy pakacha's deps):**
| pakacha (reference) | heitsi (locked) | Where |
|---------------------|-----------------|-------|
| `initConfig()` + `GetEnvWithDefault`/`MustGetEnv` (viper) | `cfg := MustLoadConfig()` via `caarlos0/env` (see config.go below) | top of `main` |
| `logger.New(logLevel)` (zerolog) | `logger := sharedlogger.New(cfg.LogLevel)` (slog JSON handler) | logger init |
| `setupDatabase(...)` returning `*gorm.DB` (L290-311) | `pool := db.MustPool(ctx, cfg.DatabaseURL)` returning `*pgxpool.Pool`; `defer pool.Close()` | DB init |
| `runMigrations(...)` via `db.AutoMigrate(&Struct{}...)` (L313-355) | `db.Migrate(ctx, sqlDB)` via embedded goose (run behind a flag/CLI, NOT silent boot in prod) | migrations |
| `*Repository(db *gorm.DB)` | `*Repository(pool *pgxpool.Pool)` wrapping the sqlc querier | repo init |

> KEEP from pakacha: the explicit, top-to-bottom, no-DI-framework wiring; the single
> `api.Handler(&api.HandlerConfig{...})` call as the one assembly point (D-12). DROP: the global
> `initConfig()` side-effect, all GORM/zerolog/redis/firebase/erpnext init noise (Phase-0 gateway
> needs only config → logger → pgxpool → router; NATS is a later seam).

---

### `services/<name>/config.go` (config)

**Analog:** `/home/tonny/pakacha_backend/config.go` (entire file, 44 lines)

**pakacha pattern (REJECT the mechanism, keep the role):** package-level `viper.AutomaticEnv()` +
`MustGetEnv`/`GetEnvWithDefault` string helpers (L10-43).

**REQUIRED TRANSLATION → `caarlos0/env/v11` typed struct:**
```go
// services/<name>/config.go  (heitsi — replaces viper string-bag)
package main

import "github.com/caarlos0/env/v11"

type Config struct {
    Port        string `env:"PORT" envDefault:"8080"`
    LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
    DatabaseURL string `env:"DATABASE_URL,required"`   // pgx DSN, e.g. postgres://...
    // NATSURL   string `env:"NATS_URL"`               // seam only; not used in Phase 0
}

func MustLoadConfig() Config {
    var c Config
    if err := env.Parse(&c); err != nil { panic(err) }
    return c
}
```
> `env:"...,required"` replaces pakacha's `MustGetEnv` panic-on-missing; `envDefault:"..."` replaces
> `GetEnvWithDefault`. pakacha builds a `host=... port=...` DSN string in `setupDatabase` (main.go
> L298-301) — heitsi takes a single `DATABASE_URL` DSN consumed directly by `pgxpool.New`.

---

### `services/<name>/api/routes.go` (route + wiring, request-response)

**Analog:** `/home/tonny/pakacha_backend/api/routes.go`

**`HandlerConfig` dependency struct pattern to ADOPT** (D-12), lines 29-56:
```go
// HandlerConfig contains all dependencies for API handlers  (pakacha api/routes.go L29-56)
type HandlerConfig struct {
    LoggerService   *logger.Logger
    UserService     *user.Service
    CategoryService *category.Service
    // ... one field per domain service + shared clients
}
```

**`Handler(config) http.Handler` construction + mount pattern**, lines 59-180:
```go
func Handler(config *HandlerConfig) http.Handler {
    router := httprouter.New()
    authRequired  := AuthMiddleware(config.LoggerService, config.JWTService)
    adminRequired := AdminMiddleware(config.LoggerService)
    adminOnly := func(h httprouter.Handle) httprouter.Handle { return authRequired(adminRequired(h)) }

    router.GET("/health", HealthCheck(config.LoggerService))
    router.GET("/api/users/me", authRequired(GetProfile(config)))
    router.POST("/api/categories", adminOnly(CreateCategory(config)))
    // ...
    return CORSMiddleware(config.AllowedOrigins, router)
}
```

**REQUIRED TRANSLATION → Chi v5:**
| pakacha (httprouter) | heitsi (Chi v5) |
|----------------------|-----------------|
| `router := httprouter.New()` | `r := chi.NewRouter()` |
| `router.GET("/health", HealthCheck(...))` where handler is `httprouter.Handle` (`func(w,r,httprouter.Params)`) | `r.Get("/health", config.Health)` where handler is stdlib `http.HandlerFunc` (`func(w,r)`) |
| path params `ps.ByName("id")` | `chi.URLParam(r, "id")` |
| middleware composition `adminOnly := authRequired(adminRequired(h))` (per-route wrap) | Chi `r.Use(...)` / `r.Group(func(r chi.Router){ r.Use(RequireRole("admin")); ... })` |
| `CORSMiddleware(origins, router)` wrapping the whole router | `r.Use(...)` global middleware (correlation-ID FIRST, then tenant-context) |

> KEEP: the `HandlerConfig` struct as the single wiring seam, one mount block, handlers built from
> `config`. In heitsi, prefer **methods on `*HandlerConfig`** (`config.Health`, `config.Ready`) over
> pakacha's closure-returning-`Handle` style, since Chi handlers are plain `http.HandlerFunc` (see
> RESEARCH Pattern 6 — it already shows `func (h *HandlerConfig) Health(...)`).

---

### `services/<name>/api/middleware.go` (middleware, request-response)

**Analog:** `/home/tonny/pakacha_backend/api/middleware.go`

**Context-key + role-extraction pattern to ADOPT**, lines 15-20 + 94-118:
```go
type contextKey string
const (
    contextKeyUserID contextKey = "user_id"
    contextKeyRole   contextKey = "role"
)
// AdminMiddleware ensures the user has admin role  (L94-106)
func AdminMiddleware(log *logger.Logger) func(httprouter.Handle) httprouter.Handle {
    return func(next httprouter.Handle) httprouter.Handle {
        return func(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
            role, ok := r.Context().Value(contextKeyRole).(string)
            if !ok || role != "admin" { http_utils.Forbidden(log, w, r); return }
            next(w, r.WithContext(r.Context()), ps)
        }
    }
}
// typed context getters  (L108-118)
func GetRoleFromContext(ctx context.Context) (string, bool) { ... }
```

**REQUIRED TRANSLATIONS — and what Phase 0 ADDS that pakacha lacks:**
| pakacha pattern | heitsi translation |
|-----------------|--------------------|
| `func(httprouter.Handle) httprouter.Handle` signature | `func(http.Handler) http.Handler` (Chi-native) |
| `AdminMiddleware` role gate (string `=="admin"`) | `RequireRole(roles ...string)` — thin RBAC per RESEARCH Pattern 5 (TEN-03); read role from ctx |
| `http_utils.Forbidden(log, w, r)` (zerolog-backed) | shared-http `Forbidden(...)` (slog-backed) — see Shared Patterns |
| typed ctx getters (`GetRoleFromContext`) | KEEP verbatim shape; add `TenantFromContext`/`LoggerFromContext` |
| **(absent in pakacha)** | **ADD `CorrelationID(base *slog.Logger)` middleware** (OBS-02) — read/generate `X-Correlation-ID`, stash `slog.With(...)` logger in ctx. See RESEARCH Pattern 7. Lives in `packages/shared-logger`, used here. |
| **(absent in pakacha)** | **ADD tenant-context middleware** — resolve `tenant_id` from validated claim into ctx (TEN-01 seam); downstream `WithTenant` tx helper does the `SET LOCAL` (RESEARCH Pattern 4). |

> pakacha's `CORSMiddleware` (L26-62) is a clean stdlib `func(next http.Handler) http.Handler` — it
> is already Chi-compatible and a good shape reference for writing the correlation-ID/tenant
> middleware (both are the same `http.Handler`→`http.Handler` form, NOT the httprouter form).

---

### `services/<name>/api/<domain>_handler.go` (controller, CRUD)

**Analog:** `/home/tonny/pakacha_backend/api/user_handler.go`

**Handler-from-config + decode → service → respond pattern to ADOPT**, lines 14-60 + 147-164:
```go
func GetProfile(config *HandlerConfig) httprouter.Handle {           // L15
    return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
        userID, ok := GetUserIDFromContext(r.Context())             // ctx extraction
        if !ok { http_utils.Unauthorized(config.LoggerService, w, r); return }
        user, err := config.UserService.GetByID(r.Context(), userID)
        if err != nil { http_utils.HandleErrorResponse(config.LoggerService, w, r, http.StatusNotFound, err); return }
        http_utils.HandleSuccessResponse(config.LoggerService, w, r, user)
    }
}
// decode body pattern  (L42-50)
var req struct{ Name, Email, Address string `json:"..."` }
if err := json.NewDecoder(r.Body).Decode(&req); err != nil { /* 400 */ }
// path param + parse  (L149-151)
id, err := uuid.Parse(ps.ByName("id"))
```

**REQUIRED TRANSLATIONS → Chi + slog:**
| pakacha | heitsi |
|---------|--------|
| `func XHandler(config *HandlerConfig) httprouter.Handle { return func(w,r,ps){...} }` | `func (h *HandlerConfig) XHandler(w http.ResponseWriter, r *http.Request) {...}` (method) |
| `ps.ByName("id")` | `chi.URLParam(r, "id")` |
| `http_utils.HandleSuccessResponse/HandleErrorResponse/Unauthorized` (zerolog) | shared-http equivalents (slog) — same `StandardResponse{success,message,data}` envelope |
| `GetUserIDFromContext(ctx)` | KEEP shape; for tenant-scoped ops also pull `TenantFromContext(ctx)` and pass `tenant_id` to the service (TEN-01) |

> KEEP: the `config`-carries-services pattern, the decode→service→standard-response flow, the
> per-domain handler file (one file per domain, never inside the domain package — D-13). For Phase 0
> the only handlers needed are health/ready; full CRUD handlers arrive in later phases but follow
> exactly this shape.

---

### `services/<name>/api/health_handler.go` (controller, request-response)

**Analog:** `/home/tonny/pakacha_backend/api/routes.go` lines 182-192 (`HealthCheck`)

```go
// pakacha api/routes.go L182-192 — liveness only, no readiness
func HealthCheck(loggerService *logger.Logger) httprouter.Handle {
    return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
        response := map[string]string{"status": "healthy", "service": "pakacha"}
        w.Header().Set("Content-Type", "application/json")
        json.NewEncoder(w).Encode(response)
    }
}
```

**REQUIRED TRANSLATION + EXTENSION (OBS-01 needs BOTH `/health` and `/ready`):** pakacha only has
liveness. Split per RESEARCH Pattern 6 — `/health` returns 200 unconditionally; `/ready` pings the
pgxpool (and NATS where present) and returns 503 if down:
```go
// heitsi api/health_handler.go  (Chi methods on *HandlerConfig)
func (h *HandlerConfig) Health(w http.ResponseWriter, r *http.Request) {
    writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}
func (h *HandlerConfig) Ready(w http.ResponseWriter, r *http.Request) {
    ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second); defer cancel()
    if err := h.Pool.Ping(ctx); err != nil {
        writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": "down"}); return
    }
    writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
```
> `HandlerConfig` must carry `Pool *pgxpool.Pool` (pakacha carries domain services + clients; heitsi
> adds the pool + base `*slog.Logger`).

---

### `services/<name>/<domain>/entity.go` (model)

**Analog:** `/home/tonny/pakacha_backend/user/entity.go`

```go
// pakacha user/entity.go L11-37 — GORM-tagged struct + BeforeCreate UUID + TableName
type User struct {
    ID    uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
    Phone string    `gorm:"size:20;uniqueIndex;not null" json:"phone"`
    Role  string    `gorm:"size:20;default:customer" json:"role"`
    // ...
}
func (u *User) BeforeCreate(tx *gorm.DB) error { if u.ID == uuid.Nil { u.ID = uuid.New() }; return nil }
func (User) TableName() string { return "users" }
```

**REQUIRED TRANSLATIONS:**
- **DROP `gorm:"..."` struct tags** — schema lives in goose SQL migrations, NOT struct tags. Keep
  only `json:"..."` tags.
- **DROP `BeforeCreate(tx *gorm.DB)` hook** — generate UUIDs explicitly with `uuid.NewV7()` (D-06)
  in the service before insert (pakacha used `uuid.New()` = v4; heitsi MUST use `NewV7()`).
- **DROP `TableName()` GORM hook** — sqlc maps queries to tables by SQL.
- For tenant-scoped entities, the struct carries `TenantID uuid.UUID json:"tenant_id"` as a
  first-class field (TEN-01); reference entities use UUIDv7 PKs (D-03), telemetry entities carry a
  `bigint ID` + `tenant_id` + `received_at` (D-01/D-02).
> Many heitsi entity structs can simply be the **sqlc-generated row types** re-exported; hand-written
> `entity.go` is for domain types that differ from the raw row. Confirm split with planner.

---

### `services/<name>/<domain>/repository.go` (repository, CRUD)

**Analog:** `/home/tonny/pakacha_backend/user/repository.go`

**Repository interface + constructor pattern to ADOPT**, lines 12-46:
```go
// pakacha user/repository.go L12-46
type Repository interface {
    Create(ctx context.Context, user *User) error
    GetByID(ctx context.Context, id uuid.UUID) (*User, error)
    GetByPhone(ctx context.Context, phone string) (*User, error)
    // ...
}
type PostgresRepository struct{ db *gorm.DB }
func NewRepository(db *gorm.DB) Repository { return &PostgresRepository{db: db} }
func (r *PostgresRepository) GetByID(ctx context.Context, id uuid.UUID) (*User, error) {
    var user User
    if err := r.db.WithContext(ctx).First(&user, "id = ?", id).Error; err != nil { return nil, err }
    return &user, nil
}
```

**REQUIRED TRANSLATION → sqlc-querier-wrapping repository (the single biggest dep change):**
| pakacha (GORM) | heitsi (sqlc + pgx) |
|----------------|---------------------|
| `type PostgresRepository struct{ db *gorm.DB }` | `type Repository struct{ q *sqlc.Queries }` (or `pool *pgxpool.Pool` + `sqlc.New(pool)`) |
| `NewRepository(db *gorm.DB) Repository` | `NewRepository(pool *pgxpool.Pool) *Repository` |
| `r.db.WithContext(ctx).First(&u, "id = ?", id)` | `r.q.GetDeviceByID(ctx, params)` — call a sqlc-generated method |
| `Where("id IN ?", ids)` dynamic queries | hand-written `*.sql` in `queries/`, sqlc-generated typed method |
| **(implicit, MISSING in pakacha — no multi-tenancy)** | **every method MUST take `tenantID uuid.UUID` and pass it as a sqlc query param** (TEN-01, RESEARCH Pattern 3) — a query without the tenant param won't compile |
| tenant-scoped read_model access | wrap in `WithTenant(ctx, pool, tenantID, fn)` tx helper that `SET LOCAL app.tenant_id` (RESEARCH Pattern 4) before calling the querier |

> KEEP: the `Repository` interface boundary + `NewRepository(...)` constructor + thin
> ctx-first methods. REJECT: GORM's `*gorm.DB`, `WithContext`, `First/Find/Where/Save/Count`,
> soft-delete `gorm.DeletedAt`. The interface stays; the implementation calls sqlc, not GORM.

---

### `services/<name>/<domain>/service.go` (service, CRUD)

**Analog:** `/home/tonny/pakacha_backend/user/service.go`

**This is the CLEANEST analog — almost no translation needed** (it already depends only on the
`Repository` interface + `uuid` + stdlib, NO GORM/zerolog/viper). ADOPT verbatim in shape, lines
11-51:
```go
// pakacha user/service.go L11-51
var ( ErrUserNotFound = errors.New("user not found"); ErrInvalidPhone = errors.New("...") )
type Service struct { repo Repository }
func NewService(repo Repository) *Service { return &Service{repo: repo} }
func (s *Service) Create(ctx context.Context, phone string) (*User, error) {
    if phone == "" { return nil, ErrInvalidPhone }          // validation in service layer
    existing, _ := s.repo.GetByPhone(ctx, phone)            // business rule
    if existing != nil { return nil, ErrPhoneExists }
    user := &User{Phone: phone}
    if err := s.repo.Create(ctx, user); err != nil { return nil, err }
    return user, nil
}
```

**REQUIRED TRANSLATIONS (minimal):**
- Package-level sentinel errors (`ErrXNotFound`) — KEEP this pattern verbatim.
- `Service struct{ repo Repository }` + `NewService(repo) *Service` — KEEP verbatim (D-13).
- Validation/business rules live HERE (not in handler) — KEEP.
- **ADD:** every tenant-scoped method takes `tenantID uuid.UUID` and threads it to the repository
  (TEN-01). **CHANGE:** any `uuid.New()` (v4) → `uuid.NewV7()` (v7, D-06) when minting entity IDs.
- DROP pakacha's optional `SyncFunc`/`OnStatusChange` hook fields (ERPNext-specific noise).

---

### `services/<name>/db/pool.go` (utility)

**Analog:** `/home/tonny/pakacha_backend/main.go` lines 290-311 (`setupDatabase`)

```go
// pakacha main.go L290-311 — builds DSN, gorm.Open, fatal-on-error
func setupDatabase(loggerService *logger.Logger) *gorm.DB {
    dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s", ...)
    db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
    if err != nil { loggerService.Fatal(ctx, "Failed to connect: %v", err); panic(err) }
    return db
}
```

**REQUIRED TRANSLATION → pgxpool (live in `db/pool.go`, not inline in main):**
```go
// heitsi db/pool.go
func MustPool(ctx context.Context, dsn string) *pgxpool.Pool {
    pool, err := pgxpool.New(ctx, dsn)          // dsn = cfg.DatabaseURL (single DSN, not host=... bag)
    if err != nil { panic(err) }
    if err := pool.Ping(ctx); err != nil { panic(err) }
    return pool
}
```
> pakacha assembles a `host=... port=...` DSN from 6 env vars; heitsi takes one `DATABASE_URL`.
> pakacha returns `*gorm.DB`; heitsi returns `*pgxpool.Pool`. The `Ping` here is the same dependency
> check the `/ready` handler reuses.

---

### `services/<name>/db/migrate.go` (utility, batch)

**Analog:** `/home/tonny/pakacha_backend/main.go` lines 313-355 (`runMigrations`)

```go
// pakacha main.go L313-355 — GORM AutoMigrate from struct list + ad-hoc ALTERs
func runMigrations(log *logger.Logger, db *gorm.DB) {
    db.AutoMigrate(&category.Category{}, &user.User{}, &product.Product{}, ...)
    db.Exec("ALTER TABLE order_items ALTER COLUMN product_id DROP NOT NULL")
}
```

**REQUIRED TRANSLATION → embedded goose plain-SQL (NO struct-driven migration):**
```go
// heitsi db/migrate.go  (RESEARCH "Embedded goose migrations" example)
//go:embed migrations/*.sql
var migrationsFS embed.FS
func Migrate(ctx context.Context, db *sql.DB) error {
    goose.SetBaseFS(migrationsFS)
    if err := goose.SetDialect("postgres"); err != nil { return err }
    return goose.Up(db, "migrations")     // run via CLI/deploy step, not silent boot in prod
}
```
> Fundamental shift: pakacha derives schema from GORM struct tags + `AutoMigrate` + hand `Exec`
> ALTERs (anti-pattern for heitsi's schema-first gateway). heitsi authors schema as versioned goose
> `+goose Up/Down` SQL files (the partitioned-table DDL, RLS, composite PKs all live there). goose
> needs `*sql.DB` (stdlib) — open one via `stdlib.OpenDBFromPool`/`pgx stdlib` alongside the pgxpool,
> OR run goose CLI. Migrations are the SOURCE for sqlc's `schema:` too.

---

### `services/<name>/db/seed.go` (utility, batch)

**Analog:** `/home/tonny/pakacha_backend/db/seed.go` (lines 1-40 read)

```go
// pakacha db/seed.go L20-39 — deterministic seed UUIDs + idempotent skip-if-exists
var seedNamespace = uuid.NewSHA1(uuid.NameSpaceDNS, []byte("pakacha.seed"))
func seedUUID(name string) uuid.UUID { return uuid.NewSHA1(seedNamespace, []byte(name)) }
func RunSeeder(db *gorm.DB, log *logger.Logger) error {
    var count int64; db.Model(&product.Product{}).Count(&count)
    if count > 0 { log.Info(ctx, "skipping"); return nil }   // idempotent guard
    // ...
}
```

**REQUIRED TRANSLATION:** KEEP the deterministic-seed-UUID + idempotent-skip-if-exists pattern
(useful for seeding the two test tenants + shared `device_id` for TEN-05). TRANSLATE GORM
`db.Model().Count()` → sqlc count query; `*gorm.DB` → `*pgxpool.Pool`; zerolog → slog. Note: for
TEN-05 the test harness seeds tenants itself (RESEARCH `seedTenantWithDevice`), so a full
`db/seed.go` is optional in Phase 0.

---

### `packages/shared-logger/*.go` (utility)

**Analog:** `/home/tonny/pakacha_backend/pkg/logger/logger.go`

```go
// pakacha pkg/logger/logger.go L22-52 — zerolog wrapper, level switch, New(level)
type Logger struct{ logger *zerolog.Logger }
func New(level string) *Logger {
    var l zerolog.Level; switch strings.ToLower(level) { case "info": l = zerolog.InfoLevel; ... }
    zerolog.SetGlobalLevel(l)
    logger := zerolog.New(os.Stdout).With().Timestamp().Logger()
    return &Logger{logger: &logger}
}
```

**REQUIRED TRANSLATION → `log/slog` (stdlib JSON handler) — the WHOLE dep changes:**
```go
// heitsi packages/shared-logger
func New(level string) *slog.Logger {
    var lvl slog.Level
    switch strings.ToLower(level) {
    case "debug": lvl = slog.LevelDebug
    case "warn":  lvl = slog.LevelWarn
    case "error": lvl = slog.LevelError
    default:      lvl = slog.LevelInfo
    }
    return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
```
> KEEP: the `New(level string)` constructor + level-string switch shape (OBS-02 / CLAUDE.md slog
> mandate). DROP: the entire zerolog `Interface`/`Debug/Info/Warn/Error/Fatal(ctx, msg, args...)`
> printf-style API — heitsi code logs via `logger.Info(ctx, "msg", "key", val)` slog-style, NOT
> `Msgf`. **ADD the correlation-ID middleware + `LoggerFromContext(ctx)` helper here** (RESEARCH
> Pattern 7) so every service reuses one implementation — pakacha has no per-request correlation-ID
> logger (it logs the whole body via `http_utils`, a different approach heitsi should NOT copy).

---

### `packages/shared-config/*.go` (config, optional)

**Analog:** `/home/tonny/pakacha_backend/config.go` — same as `services/<name>/config.go` above.

Common env helpers shared across services (e.g. a base `Config` with `Port`/`LogLevel`/`DatabaseURL`
embedded into per-service configs). Same viper→caarlos0/env translation. Only create if ≥2 services
share fields; otherwise keep config service-local (D-14).

---

## Shared Patterns

### Standard HTTP response envelope + error helpers
**Source:** `/home/tonny/pakacha_backend/pkg/http_utils/http_utils.go`
**Apply to:** all handlers (`api/<domain>_handler.go`, health) — candidate `packages/shared-http`
```go
// pakacha pkg/http_utils L12-45,72-117 — StandardResponse + Success/Error/Unauthorized/Forbidden/NotFound
type StandardResponse struct {
    Success bool        `json:"success"`
    Message string      `json:"message"`
    Data    interface{} `json:"data"`
}
func HandleSuccessResponse(log, w, r, data) { ...200, StandardResponse{true,"success",data}... }
func HandleErrorResponse(log, w, r, statusCode, err) { ...StandardResponse{false, err.Error(), nil}... }
func Unauthorized/Forbidden/NotFound(log, w, r) { ...401/403/404... }
```
**TRANSLATION:** KEEP the `{success,message,data}` envelope + the helper set. REPLACE the
`*logger.Logger` (zerolog) param with `*slog.Logger` (or pull `LoggerFromContext`). DROP the
`loggerService.Raw().Info().Any("response_body", ...)` full-body logging (heitsi logs structured
fields + correlation-ID, not whole bodies — and MUST never log secrets/DSN per RESEARCH Security).
Drop `spf13/cast`-based `GetPaginationDetails` in favor of `strconv` (as pakacha's own
`user_handler.go` L123-124 already does).

### Context-key typing + typed getters
**Source:** `/home/tonny/pakacha_backend/api/middleware.go` L15-20, 108-118
**Apply to:** correlation-ID, tenant-context, role middleware
```go
type contextKey string
const contextKeyRole contextKey = "role"
func GetRoleFromContext(ctx context.Context) (string, bool) { v, ok := ctx.Value(contextKeyRole).(string); return v, ok }
```
KEEP this exact shape for heitsi's `tenantKey`/`loggerKey`/`roleKey` + `TenantFromContext` /
`LoggerFromContext` / `RoleFromContext`. Use unexported struct-key types (`type loggerKey struct{}`)
per RESEARCH Pattern 7 to avoid collisions.

### Thin RBAC role gate (TEN-03)
**Source:** `/home/tonny/pakacha_backend/api/middleware.go` L94-106 (`AdminMiddleware`)
**Apply to:** admin-gated routes
Generalize pakacha's hardcoded `role != "admin"` into `RequireRole(roles ...string)` reading the
role from ctx; enforce WITHIN a tenant (role is tenant-scoped). Thinnest-correct per RESEARCH
Pattern 5 — a `role` column on `users`, NOT a permission graph.

---

## No Analog Found

Files with no pakacha analog — planner uses RESEARCH.md patterns/examples instead:

| File | Role | Why no analog | Use instead |
|------|------|---------------|-------------|
| `services/<name>/migrations/*.sql` | migration | pakacha uses GORM `AutoMigrate` from struct tags — no SQL migrations exist | RESEARCH "Embedded goose migrations" + Patterns 1,2,4,5 (reference tables, partitioned telemetry, RLS, users/role DDL) |
| `services/<name>/queries/*.sql` + `db/sqlc/` + `sqlc.yaml` | repository | pakacha uses GORM (no sqlc/codegen) | RESEARCH Pattern 3 (tenant-param queries) + `sqlc.yaml` example |
| `packages/shared-events/envelope.go` | model (event-driven) | greenfield contract; pakacha has no CDC/event envelope | RESEARCH "Shared event envelope" code example (D-05/D-10) |
| `services/<name>/.../isolation_test.go` (+ schema/reference/partition tests) | test | pakacha ships no tests / no testcontainers | RESEARCH "TEN-05 cross-tenant isolation test" + Validation Architecture (testcontainers-go + goose) |
| `services/<name>/Dockerfile` | config | pakacha Dockerfile not in scope of this map | CLAUDE.md "Docker multi-stage (distroless/static)" |
| `go.work` + per-service `go.mod` | config | pakacha is single-module (one `go.mod`) | RESEARCH D-14 resolution (go.work workspace + per-service modules); pakacha's single-module is explicitly NOT followed here |
| `infrastructure/postgres/*`, `infrastructure/docker/docker-compose.yml` | config | no analog | RESEARCH "Recommended Project Structure" + Environment Availability (pg16 + pg_partman, wal_level=logical) |

---

## Metadata

**Analog search scope:** `/home/tonny/pakacha_backend` (root + `api/` + `user/` domain triad +
`pkg/logger` + `pkg/http_utils` + `db/`). 71 Go files enumerated; 13 read in full or in load-bearing
range.
**Files scanned:** main.go, config.go, api/routes.go, api/middleware.go, api/user_handler.go,
user/{entity,repository,service}.go, pkg/logger/logger.go, pkg/http_utils/http_utils.go, db/seed.go.
**heitsi in-repo analogs:** none (greenfield — only README.md + .planning/).
**Pattern extraction date:** 2026-06-20

**Single most important translation rule for the planner/executor:** Adopt pakacha's **STRUCTURE**
(composition-root `main.go` → `HandlerConfig` wiring → flat `entity/repository/service` domain
triad → `api/` transport separation). REJECT pakacha's **LIBRARIES** at every seam:
`gorm.Open`→`pgxpool.New`, `AutoMigrate`→goose SQL, GORM repo→sqlc-querier-wrapping repo,
`zerolog`→`slog`, `julienschmidt/httprouter`→Chi v5, `spf13/viper`→`caarlos0/env`, `uuid.New()`
(v4)→`uuid.NewV7()`. And ADD what pakacha lacks because it is single-tenant: a mandatory `tenant_id`
on every entity/query/index, correlation-ID logging middleware, and the `WithTenant`/`SET LOCAL`
RLS tx helper.
```
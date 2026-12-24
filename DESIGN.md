# kodo: Uptime Monitor, Incident Alerting, and Public Status Page Backend

> **Project config:** Name: `kodo` | Module: `github.com/deepcfr/kodo` | Router: stdlib `net/http` (`http.ServeMux`) | Current phase: **Phase 1 (Skeleton & Boot)**

Complete design document. Give this file to a coding agent as project context.

## 0. Context for the agent

The developer is an experienced TypeScript/Node backend engineer who has just finished learning Go syntax and concurrency basics (goroutines, channels, WaitGroup, mutex, select). This is their first serious Go project. The goals are:

1. Learn production grade Go backend patterns by building something real.
2. Learn backend and systems concepts: leases, work queues in SQL, outbox, idempotency, backpressure, partitioning, caching, rate limiting, SSRF defense, observability.
3. Produce a portfolio project with a clear HLD, decision log and tests.

Suggested working mode (the developer can edit this section):

* Explain the theory of each concept in plain language before the code, with the specific Go and Postgres terms named.
* Prefer guiding, reviewing and pointing out mistakes over dumping complete solutions. Write full code only when asked.
* Follow the build phases in section 14 in order. Do not add Level 2 features early. Each Level 2 phase starts by breaking the simple version on purpose, then fixing it.
* Idiomatic Go: small interfaces defined by the consumer, errors as values with wrapping (`%w`), context as first parameter, no global state, table driven tests, `-race` clean.

## 1. What the system does end to end

1. **Users and auth.** Sign up, log in (JWT access tokens), manage monitors. Every query checks ownership via `user_id`.
2. **Monitors CRUD.** Users register endpoints to watch: name, url, slug, interval_sec, timeout_ms, expected_status, is_active, optional webhook url and secret.
3. **Background checker engine (real concurrency).** A scheduler claims monitors that are due, pushes them on a bounded jobs channel, and a fixed pool of N workers probes the URL with `http.Client` and `context.WithTimeout`, recording status code, latency and up or down.
4. **Incident detection and async alerts.** When a monitor transitions UP to DOWN or DOWN to UP (using failure and success thresholds, not a single probe), an incident is opened or resolved in Postgres and an alert row is written in the same transaction. An async dispatcher sends the webhook with retries and backoff.
5. **Public status page and minimal UI.** `GET /api/v1/status/{slug}` returns live status, uptime percentage and recent checks, cached in Redis and invalidated when state changes. A small frontend in `web/` shows a dashboard (manage monitors) and the public status page, with live updates over SSE.
6. **Production hardening.** Rate limiting, structured logs with `log/slog`, graceful shutdown of the HTTP server and all background workers, Prometheus metrics, `/debug/pprof`, load testing, Docker deployment.

## 2. Tech stack

| Layer | Choice | Why |
|---|---|---|
| Language | Go 1.27 (`go 1.27.5`) | Static binary, built in concurrency and profiling |
| HTTP router | stdlib `net/http` (`http.ServeMux`) | Zero framework magic, Go 1.22+ method + path param routing |
| Database | PostgreSQL 17 + `github.com/jackc/pgx/v5` (pgxpool) | Native driver, raw SQL, no ORM magic |
| Migrations | `github.com/pressly/goose/v3` | Plain `.sql` up and down files, CLI or embedded |
| Cache, rate limit, pubsub | Redis 7 + `github.com/redis/go-redis/v9` | Status cache, sliding window limiter, SSE fanout |
| Auth | `golang.org/x/crypto/bcrypt` + `github.com/golang-jwt/jwt/v5` | Standard password hashing and JWT |
| Config and logging | `log/slog` + `os.Getenv` + `github.com/joho/godotenv` (dev) | Typed config, structured logs, minimal deps |
| Singleflight | `golang.org/x/sync/singleflight`, `golang.org/x/sync/errgroup` | Cache stampede protection, goroutine groups |
| Metrics | `github.com/prometheus/client_golang` | RED metrics and queue depth gauges |
| Frontend (`web/`) | Minimal Vite + React, or Tailwind + vanilla HTML and JS | Thin UI over the REST API |
| Profiling and load | `net/http/pprof`, `hey` or `k6` | Inspect goroutines, heap, CPU under load |
| Deploy | Docker + `docker-compose.yml` | Reproducible local stack |
| Tests | stdlib `testing`, `httptest`, `testify`, optionally `testcontainers-go` | Real Postgres in tests |

## 3. Process model

One Go binary, multiple roles selected by a flag or subcommand, so each role scales independently:

* `kodo api` runs the HTTP API, SSE, status endpoints.
* `kodo checker` runs the scheduler, worker pool, batcher, evaluator.
* `kodo alerter` runs the outbox dispatcher.
* `kodo rollup` runs the aggregation and retention job.
* `kodo all` runs everything in one process for local development.

In phases 1 to 8 only `all` is required.

## 4. High level design

```
 API TIER (stateless, many copies behind a load balancer)
 +---------+      +-------------------+        +------------------------+
 | Browser | ---> | API (net/http)  | <----> | Redis                  |
 +---------+      | auth, CRUD,       |        | cache, rate limit,     |
                  | status, SSE       |        | pub/sub                |
                  +---------+---------+        +-----------^------------+
                            |                              |
 DATA TIER                  v                              | invalidate + publish
                  +-------------------+   +-----------+    |
                  | PostgreSQL        |<->| Rollup job|    |
                  | monitors, checks, |   | aggregate,|    |
                  | incidents,        |   | partitions|    |
                  | alert_outbox,     |   | retention |    |
                  | rollups           |   +-----------+    |
                  +----^---^---^------+                    |
                       |   |   |                           |
 CHECKER ENGINE        |   |   |                           |
 +-----------+  claim  |   |   | insert checks,            |
 | Scheduler |<--------+   |   | state, incidents, outbox  |
 +-----+-----+             |   |                           |
       | jobs (bounded)    |   +----+----------------------+
       v                   |        |
 +-----------+  results    |   +----+------------+   outbox poll   +-----------------+
 | Worker    |-----------> +-->| Batcher +       |                 | Alert dispatcher|
 | pool (N)  |  (bounded)      | evaluator       |                 | retries, HMAC,  |
 +-----+-----+                 +-----------------+                 | circuit breaker |
       |                                                           +--------+--------+
       v                                                                    v
 OUTSIDE WORLD: Monitored URLs (untrusted)                       Customer webhooks
```

## 5. Component responsibilities

### 5.1 API server
Auth, monitor CRUD, public status endpoint, SSE stream. Holds no important in memory state, so multiple copies can run. Uses `http.Server` with read, write and idle timeouts, middleware chain (request id, logger, recoverer, auth, rate limit), `context.WithValue` for user id, and `srv.Shutdown(ctx)` on exit.

### 5.2 Scheduler
Every tick (about 1 second) claims monitors whose `next_check_at <= now()` using a lease (see 6.2), and pushes jobs into a bounded channel. If the channel is full the scheduler stops claiming (backpressure).

### 5.3 Worker pool
Fixed N goroutines reading the jobs channel. Shared `http.Transport` (connection pooling, keepalive), per probe `context.WithTimeout`, response body capped with `io.LimitReader`, redirect cap via `CheckRedirect`, `httptrace` capturing DNS, connect, TLS and time to first byte. The dialer rejects private and metadata IPs (see section 10). `recover()` inside the worker loop so one panic never kills the pool.

### 5.4 Batcher and evaluator
Results go on a bounded results channel. The batcher flushes every 500 rows or 500ms using pgx `CopyFrom` into the current day partition of `checks`. The evaluator updates per monitor streaks. When a threshold is crossed it runs one transaction that updates monitor state, opens or resolves the incident, and inserts an `alert_outbox` row. After commit it deletes the status cache key and publishes a Redis event.

### 5.5 Alert dispatcher
Polls `alert_outbox` with `FOR UPDATE SKIP LOCKED`. Signs the payload with HMAC SHA256 using the monitor's webhook secret, adds an idempotency key header, POSTs with a timeout. Retries with exponential backoff plus jitter. Per destination circuit breaker. Moves to a dead state after N attempts.

### 5.6 Rollup and retention
Uses `pg_try_advisory_lock` so only one instance runs it. Computes hourly aggregates (count, failures, p50, p95) into `check_rollups_hourly`, creates tomorrow's `checks` partition in advance, drops partitions older than the retention window.

### 5.7 Redis
1. Status page cache (cache aside, about 30s TTL).
2. Sliding window rate limiter implemented as a Lua script for atomicity.
3. Pub/sub so an SSE client on one API instance sees a state change detected by another process.

### 5.8 Observability
`log/slog` JSON logs with request id and monitor id. Prometheus metrics: `checks_total{result}`, `check_duration_seconds` histogram, `jobs_queue_depth`, `results_queue_depth`, `outbox_pending`, `alert_attempts_total{result}`, `db_pool_in_use`. pprof on a localhost only port. `/livez` (process is alive) and `/readyz` (Postgres and Redis reachable).

## 6. Data model

### 6.1 Tables

```sql
users(id uuid pk, email unique, password_hash, created_at)

monitors(
  id uuid pk, user_id fk, name, url, slug unique,
  interval_sec, timeout_ms, expected_status, is_active,
  state text,                    /* up, down, unknown */
  fail_streak int, ok_streak int,
  next_check_at timestamptz,     /* when it is due */
  lease_until timestamptz,       /* claimed until, crash safe */
  lease_owner text,
  webhook_url, webhook_secret,
  created_at
)
/* index */ monitors(next_check_at) WHERE is_active

checks(                          /* append only, very large; unpartitioned in Core, partitioned daily in Phase 12 */
  monitor_id, checked_at, ok, status_code,
  latency_ms, dns_ms, connect_ms, tls_ms, ttfb_ms,
  error, probe_node
) PARTITION BY RANGE (checked_at)   /* one partition per day */
/* index */ checks(monitor_id, checked_at DESC)

incidents(id, monitor_id, started_at, resolved_at NULL, cause)
/* the database guarantees one open incident per monitor */
CREATE UNIQUE INDEX one_open_incident ON incidents(monitor_id) WHERE resolved_at IS NULL;

alert_outbox(
  id, incident_id, event, destination, payload jsonb,
  status,                        /* pending, sent, dead */
  attempts, next_attempt_at, last_error, created_at,
  UNIQUE(incident_id, event)     /* idempotency */
)

check_rollups_hourly(monitor_id, hour, total, failures, p50, p95, PRIMARY KEY(monitor_id, hour))
```

Every query on monitors, checks and incidents from the API must include the owning `user_id` to prevent IDOR (user A reading user B's data by guessing an id).

### 6.2 The scheduler claim query

```sql
UPDATE monitors SET lease_until = now() + interval '30 seconds', lease_owner = $1
WHERE id IN (
  SELECT id FROM monitors
  WHERE is_active AND next_check_at <= now()
    AND (lease_until IS NULL OR lease_until < now())
  ORDER BY next_check_at
  LIMIT 200
  FOR UPDATE SKIP LOCKED
)
RETURNING id, url, timeout_ms, expected_status;
```

Why: `FOR UPDATE SKIP LOCKED` locks chosen rows and skips rows another transaction already locked, so two schedulers get different rows instead of blocking. The lease means a monitor claimed by a crashed checker becomes claimable again when the lease expires. Always use the database clock (`now()`), never application server clocks, because servers disagree about time.

## 7. API surface

* Operational (root): `GET /health` (pings Postgres and Redis), `GET /livez`, `GET /readyz`, `GET /metrics`
* Auth (`/api/v1`): `POST /api/v1/auth/register`, `POST /api/v1/auth/login`
* JWT protected (`/api/v1`): `GET/POST /api/v1/monitors`, `GET/PATCH/DELETE /api/v1/monitors/{id}`, `GET /api/v1/monitors/{id}/checks` (keyset pagination), `GET /api/v1/monitors/{id}/incidents`
* Public (`/api/v1`): `GET /api/v1/status/{slug}` (Redis cached), `GET /api/v1/status/{slug}/stream` (SSE)

Error mapping: 400 validation, 401 unauthenticated, 403 or 404 for not owned (prefer 404 to avoid leaking existence), 409 conflict (duplicate slug), 429 rate limited, 503 dependency down.

## 8. Key flows

### 8.1 Check lifecycle
1. Scheduler runs the lease query and gets up to 200 due monitors.
2. Jobs are pushed to a bounded channel. If full, the scheduler stops claiming.
3. A worker probes via the SSRF safe client with a timeout and records status, latency and timing breakdown.
4. The result goes to the results channel. The batcher flushes with `CopyFrom`.
5. The evaluator updates streaks, sets `next_check_at = now + interval + jitter`, clears the lease. If a threshold is crossed, one transaction updates state, opens or resolves the incident and inserts the outbox row.
6. After commit: delete the status cache key, publish on Redis so SSE clients update.

### 8.2 Alert delivery
1. The outbox row was written in the same transaction as the incident change, so it exists if and only if the change committed.
2. Dispatcher claims pending rows whose `next_attempt_at` has passed with `SKIP LOCKED`.
3. Build payload, sign with HMAC SHA256, add idempotency key header, POST with timeout.
4. 2xx marks sent. Failure increments attempts and schedules retry with exponential backoff and jitter.
5. Circuit breaker per destination host. After N attempts mark dead.

### 8.3 Public status read
1. Sliding window rate limiter checks the caller IP.
2. Redis `GET status:{slug}`. Hit returns immediately.
3. Miss: `singleflight` makes concurrent misses share one DB query for monitors, rollups and recent checks.
4. `SET` with 30s TTL. State changes also delete the key.

### 8.4 Create monitor
1. Auth middleware verifies JWT, puts userID in context.
2. Validate: URL scheme (http, https), minimum interval, unique slug, SSRF pre check (resolve DNS, reject private ranges). Checked again at dial time.
3. Insert with `next_check_at = now + random jitter`.
4. Scheduler picks it up on a later tick. The API never calls the checker directly, Postgres is the handoff.

## 9. Incident logic (hysteresis)

A single failed probe must not page anyone. Per monitor keep `fail_streak` and `ok_streak`.

* State UNKNOWN and `ok_streak >= 1`: move to UP immediately on first OK probe (and UNKNOWN -> DOWN after `N` failures).
* State UP and `fail_streak >= N` (default 3): move to DOWN, open incident, enqueue DOWN alert.
* State DOWN and `ok_streak >= M` (default 2): move to UP, resolve incident, enqueue RECOVERED alert.
* A failure resets `ok_streak` to 0 and vice versa.
* Detection time is roughly `N * interval_sec` (N=3 at 30s means about 90s to learn of a real outage).

Naive flipping on every change sends an alert storm on flaky networks. Test this with a fake target that fails 30 percent of requests.

## 10. Security requirements

* **SSRF.** Users supply URLs the server fetches. Validate scheme, resolve DNS, reject loopback, private (10/8, 172.16/12, 192.168/16), link local (169.254/16, includes cloud metadata 169.254.169.254), unique local IPv6. Enforce again at connection time using a custom `net.Dialer` with a `Control` function, so DNS rebinding cannot bypass validation. Write the test first.
* **Resource limits.** Cap response body read, cap redirect count, set request timeout.
* **Webhook signing.** HMAC SHA256 of timestamp plus body in a header, timestamp included to limit replays, document constant time comparison for receivers.
* **Auth.** bcrypt with sane cost, JWT with expiry, ownership checks in every query, never log secrets or tokens.
* **Rate limits.** Login endpoint fails closed if Redis is down. Public status endpoint fails open.

## 11. Capacity math (back of envelope)

Example: 10,000 monitors, 30s interval, 400ms average latency, 10s timeout.

* Checks per second = 10,000 / 30 = about 333.
* Rows per day = 333 * 86,400 = about 28.8 million.
* Raw storage per day = rows * about 150 bytes * 1.5 (index overhead) = about 6.5 GB. At 7 days retention about 45 GB. Hence partitioning, rollups and retention are required.
* Little's Law (in flight = arrival rate * time in system): normal case 333 * 0.4 = about 133 concurrent probes. Worst case (every target hangs until timeout) 333 * 10 = about 3,333. Size the pool near twice the normal figure and let the bounded channel apply backpressure.
* Each in flight probe holds a socket. File descriptor limits (`ulimit -n`) bite before goroutine count does.
* Per row inserts would be 333 tiny transactions per second. Batching every 500ms turns this into 2 bulk inserts per second.
* Rollup rows per day = monitors * 24 = 240,000.

## 12. Failure modes and mitigations

| Failure | Expected behavior | Mechanism |
|---|---|---|
| Two checker instances | Each monitor checked once per interval | Lease plus SKIP LOCKED |
| Checker killed mid probe | Monitor reclaimed after lease expiry | Lease timeout, at least once checks |
| Crash after incident commit, before webhook | Alert still sent after restart | Transactional outbox |
| Webhook delivered twice | Receiver can ignore duplicate | Idempotency key, UNIQUE(incident_id, event) |
| Customer webhook down | Does not exhaust dispatcher workers | Backoff with jitter, circuit breaker, dead state |
| Results channel full | Scheduler stops claiming, memory bounded | Bounded channels, backpressure, queue depth metric |
| Postgres down | API 503, readyz fails, checker pauses and retries | Health checks, context timeouts, pool limits |
| Redis down | Status falls back to DB, login limit fails closed, status limit fails open | Explicit per endpoint decision |
| Cache expiry under load | 1000 concurrent misses produce 1 DB query | singleflight |
| 10k monitors due at startup | Load spreads out | Jitter on next_check_at |
| Monitor targets 127.0.0.1 or metadata IP | Rejected at validation and at dial | Dialer Control hook |
| Target returns huge body or redirects forever | Probe aborts with clear error | LimitReader, CheckRedirect cap |
| Worker panics | Job fails, pool survives | recover in worker loop, metric |
| SIGTERM during deploy | No lost writes or half sent alerts | Ordered shutdown (below) |

### Graceful shutdown order
On SIGINT or SIGTERM (use `signal.NotifyContext`):
1. Stop accepting new HTTP requests (`srv.Shutdown(ctx)` with a deadline).
2. Cancel the scheduler context so no new claims happen.
3. Let workers finish in flight probes (`WaitGroup` or `errgroup`).
4. Flush the batcher and evaluator.
5. Let the alert dispatcher finish its current send, unsent rows stay in the outbox.
6. Close pgxpool and Redis.

## 13. Folder structure

```
kodo/
  cmd/
    kodo/
      main.go                  # subcommands: api, checker, alerter, rollup, all
      routes.go                # stdlib net/http ServeMux + middleware chain
  internal/
    config/config.go           # typed Config from env
    database/postgres.go       # pgxpool setup, health ping
    store/                     # DATA LAYER (Postgres queries and Redis cache)
      errors.go                # ErrNotFound, ErrConflict
      users.go
      monitors.go              # Monitor, Check structs, claim query
      incidents.go
      outbox.go
      rollups.go
      cache.go                 # Redis status get/set/invalidate
    auth/
      jwt.go
      password.go
    middleware/
      chain.go                 # Middleware type + Chain helper
      requestid.go             # X-Request-ID generation + context helper
      logger.go                # slog request logging + statusRecorder
      recoverer.go             # panic recovery -> 500 JSON
      auth.go                  # verify Bearer JWT, put userID in context
      ratelimit.go             # Redis sliding window (Lua)
    handler/                   # HTTP LAYER
      json.go                  # readJSON, writeJSON, writeError
      health.go
      auth.go
      monitors.go
      status.go                # cached public view, singleflight
      sse.go                   # status stream
    checker/                   # CONCURRENCY ENGINE
      scheduler.go             # ticker, lease claim, push jobs
      worker.go                # pool, recover, shutdown
      probe.go                 # http probe, httptrace, limits
      batcher.go               # CopyFrom batching
      evaluator.go             # streaks, state transitions, outbox write
    alerter/
      dispatcher.go            # outbox poll, retry, backoff
      sign.go                  # HMAC
      breaker.go               # circuit breaker
    rollup/rollup.go           # aggregation, partitions, retention
    netguard/dialer.go         # SSRF safe dialer, IP range checks
    metrics/metrics.go         # Prometheus collectors
  migrations/
    00001_create_users.sql
    00002_create_monitors.sql
    00003_create_checks_partitioned.sql
    00004_create_incidents.sql
    00005_create_alert_outbox.sql
    00006_create_rollups.sql
  tools/faketarget/main.go     # fake target server for load and chaos tests
  web/                         # minimal frontend
  .env.example
  docker-compose.yml           # Postgres, Redis, API (and optionally Prometheus, Grafana)
  Dockerfile                   # multi stage Go build
  Makefile                     # run, migrate-up, test, lint, loadtest
  go.mod
```

### Go package rules to respect
1. A folder is a package. All files in `internal/handler/` start with `package handler` and can call each other's lowercase functions directly.
2. Capital letter means exported, lowercase means package private.
3. `internal/` is enforced by the compiler: only code in this module can import it.
4. `cmd/` is thin wiring only: build config, pools, stores, checker, handlers, start and stop them. No business logic in `main.go`.
5. No circular imports. Dependency direction: `cmd` to `handler`, `checker`, `alerter`, `middleware` to `store` to `database`. `store` never imports `handler`. Consumers (`handler`, `checker`) define small interfaces for the store methods they need ("accept interfaces, return structs").

## 14. Build phases

### Core (single instance, no leases or outbox yet)

- **Phase 1: Skeleton and boot** *(in progress)*
  - [x] `go.mod`, `.gitignore`, `.env.example`
  - [x] `internal/config/config.go` + `config_test.go` (`godotenv`, `caarlos0/env`, validation, table-driven tests)
  - [x] `internal/handler/json.go` (`WriteJSON`, `WriteError`, `ReadJSON`)
  - [x] `internal/handler/health.go` (`Livez`, `Readyz`, `Health`)
  - [x] `internal/handler/health_test.go` (`httptest` table-driven tests)
  - [ ] `internal/middleware/requestid.go` (`GetRequestID`, `RequestID`)
  - [ ] `internal/middleware/logger.go` (`statusRecorder`, `Logger`)
  - [ ] `internal/middleware/recoverer.go` (`Recoverer`) & `internal/middleware/chain.go` (`Chain`)
  - [ ] `cmd/kodo/routes.go` & `cmd/kodo/main.go` (`http.ServeMux`, `slog`, `http.Server`, graceful shutdown)

- **Phase 2: Postgres and migrations**
  - [ ] `docker-compose.yml` (Postgres + Redis)
  - [ ] `internal/database/postgres.go` (`pgxpool` setup + health ping)
  - [ ] `migrations/` (`goose` SQL tables: `users`, `monitors`, `checks` unpartitioned, `incidents`)
  - [ ] Update `/readyz` and `/health` to ping Postgres (`503` when down)

- **Phase 3: Auth**
  - [ ] `internal/store/users.go` (`User` model + Postgres queries)
  - [ ] `internal/auth/password.go` (`bcrypt` hash/verify) & `internal/auth/jwt.go` (sign/verify JWT)
  - [ ] `internal/handler/auth.go` (`POST /api/v1/auth/register`, `POST /api/v1/auth/login`)
  - [ ] `internal/middleware/auth.go` (Bearer JWT verification + `userID` on `r.Context()`)

- **Phase 4: Monitors CRUD and check history**
  - [ ] `internal/store/errors.go` (`ErrNotFound`, `ErrConflict`) & `internal/store/monitors.go`
  - [ ] `internal/handler/monitors.go` (`GET/POST /monitors`, `GET/PATCH/DELETE /monitors/{id}`)
  - [ ] Ownership enforcement (`user_id` on every query) & error mapping (`400`, `401`, `404`, `409`)
  - [ ] `GET /monitors/{id}/checks` (keyset pagination) & `GET /monitors/{id}/incidents`

- **Phase 5: Checker v1 (single instance)**
  - [ ] `internal/checker/` (`time.Ticker` scheduler + bounded worker pool + `http.Client` with `context.WithTimeout`)
  - [ ] Persist `checks` rows (status code, latency, error)
  - [ ] Basic incident open/resolve in `incidents` on `UP <-> DOWN` transitions

- **Phase 6: Redis (status cache and rate limiting)**
  - [ ] `internal/store/cache.go` (Redis cache-aside for `GET /api/v1/status/{slug}` + invalidation on state change)
  - [ ] `internal/handler/status.go` (public status endpoint)
  - [ ] `internal/middleware/ratelimit.go` (sliding-window Lua rate limiter; fail closed on login, fail open on public status)

- **Phase 7: Minimal frontend and SSE live updates**
  - [ ] `internal/handler/sse.go` (`GET /api/v1/status/{slug}/stream` using `http.Flusher` + Redis Pub/Sub)
  - [ ] `web/` minimal UI (monitor dashboard + public status page)

- **Phase 8: Tests, profiling, Makefile, and Docker**
  - [ ] Handler/store tests (`httptest`, `-race` clean)
  - [ ] `Makefile` (`run`, `test`, `lint`, `migrate-up`)
  - [ ] Localhost-only `net/http/pprof` server (`127.0.0.1:6060`)
  - [ ] Multi-stage `Dockerfile` + full `docker-compose.yml`

### Level 2 (each phase starts by reproducing the problem, then fixing it)

- [ ] **Phase 9: Multi-checker leases (`FOR UPDATE SKIP LOCKED`)** — Run 2 checkers, observe duplicate checks, fix with `lease_until`/`lease_owner` + `SKIP LOCKED` + proof test.
- [ ] **Phase 10: Hysteresis (flapping alerts)** — Target a 30%-failing fake server, observe alert storms, fix with `fail_streak`/`ok_streak` (`N`/`M`) thresholds.
- [ ] **Phase 11: Transactional outbox & reliable webhooks** — `kill -9` mid-alert, observe lost webhook, fix with `alert_outbox`, retries + exponential backoff + jitter, idempotency key, HMAC-SHA256 signing, per-host circuit breaker, `dead` state.
- [ ] **Phase 12: Load test, batching, partitioning & rollups** — Build `tools/faketarget`, simulate 10k monitors, watch DB choke, fix with bounded `results` batcher + `pgx.CopyFrom`, daily `RANGE` partitions on `checks`, `check_rollups_hourly`, and partition-drop retention (`pg_try_advisory_lock`).
- [ ] **Phase 13: SSRF & DNS rebinding defense** — Target `127.0.0.1` and `169.254.169.254`, write failing test first, fix with custom `net.Dialer` `Control` hook + body/redirect limits + `httptrace`.
- [ ] **Phase 14: Cache stampede (`singleflight`)** — Hammer expired status page with `k6`, observe DB spike, fix with `golang.org/x/sync/singleflight`.
- [ ] **Phase 15: Observability** — `GET /metrics` (Prometheus RED metrics, queue depths, DB pool usage) + Grafana dashboard + alerts.
- [ ] **Phase 16 (Stretch): Multi-region probe quorum** — Run multiple regional checkers (`probe_node`), require majority failure before declaring `DOWN`.

## 15. Concepts this project teaches

### Go
* Bounded channels and worker pools, backpressure
* `context` for timeouts, cancellation and request scoped values
* Ordered graceful shutdown with `errgroup`, `WaitGroup`, `signal.NotifyContext`
* `net/http` internals: Transport pooling, keepalive, `httptrace`, custom `net.Dialer` with `Control`
* pgx at depth: pool, transactions, `CopyFrom`, batch queries
* Testing: `httptest` fake targets, table driven tests, `-race`, goroutine leak checks, fake clock
* pprof: reading goroutine, heap and CPU profiles of your own service under load

### Backend
* Auth done properly: bcrypt, JWT expiry, ownership checks (IDOR)
* Cache aside, invalidation, stampede protection
* Rate limiting with a sliding window in Redis and a Lua script
* Server sent events with Redis pub/sub fanout across instances
* Migrations, partial unique indexes, partitioning, keyset pagination

### Systems and distributed
* Leases and work queues in SQL (`SKIP LOCKED`)
* Transactional outbox
* At least once delivery plus idempotency
* Exponential backoff with jitter, circuit breakers
* Little's Law and capacity planning
* Hysteresis and flap detection
* Time series storage: partitioning, rollups, retention
* Time and clocks: why leases use the database clock, wall clock versus monotonic clock
* Thundering herd: jitter on schedules, singleflight on caches
* Stretch: quorum across multiple probe nodes

### Security and operations
* SSRF and DNS rebinding defense
* Signed webhooks (HMAC, timestamps, replay protection)
* RED metrics (rate, errors, duration), histograms, queue depth gauges, structured logs with ids
* Multi stage Docker, compose, liveness versus readiness, load testing, chaos testing by killing processes

## 16. Definition of done for the project

* All core and Level 2 phases completed with tests, `go test -race ./...` clean.
* README with the HLD diagram (Excalidraw export), flow diagrams, capacity math and a decision log explaining each Level 2 fix and the failure that motivated it.
* One command (`docker compose up`) starts the full stack.
* Load test results (checks per second, queue depths, p95 latencies) recorded in the README.

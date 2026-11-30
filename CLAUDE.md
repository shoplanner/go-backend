# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

Build system is [Task](https://taskfile.dev) (`taskfile.yml`). Note: `task`, `golangci-lint` and `swag` are not
necessarily installed on PATH — the plain `go` equivalents are listed alongside.

```bash
task generate        # swag init (-g cmd/backend/main.go) + tools/openapi3conv + go generate ./...
task build           # runs generate, then builds bin/backend and bin/shoplannerctl
task run             # prepares .dev database/signing key, builds and runs the backend
task test            # go test ./... -race
task test:update     # regenerates internal/backend/functest/testdata (see Regression suite)
task lint            # golangci-lint run
task why -- generate # why that task re-runs: glob matches + changed sources (tools/task_why.py)
task fmt             # swag fmt + go fmt ./...
task export          # docker buildx image -> shoplanner.tar
task package:deb     # packaging/deb/build.sh -> dist/shoplanner-backend_<version>_<arch>.deb

go build ./...                       # compile everything (needs CGO_ENABLED=1, see below)
go test ./...                        # all tests
go test ./pkg/hashing/ -run TestHash  # single test
go test ./pkg/hashing/ -run 'TestHash/TestName' -v   # single case inside a testify suite
```

`CGO_ENABLED=1` and a C toolchain are required: the SQLite driver is `mattn/go-sqlite3`. The Dockerfile
installs `build-base sqlite-dev` for this reason.

## Debian packaging (`packaging/deb/`)

`task package:deb` (i.e. `packaging/deb/build.sh`) produces a Debian 13 (trixie) `.deb` in `dist/`. Because the
binary is cgo-linked against glibc it has to be compiled on the distribution it targets, so the whole thing —
compile *and* `dpkg-deb` — runs inside `golang:1.25.5-trixie`; the host needs only docker with buildx. The final
`deb` stage is `scratch` holding just the package, and the script exports it with `--output type=local`.
The package version comes from the commit, not from tags: `<commits on HEAD>.g<short sha>` (`120.gb344fdc`, plus
`.dirty` for an unclean tree). The commit count leads because a Debian version must start with a digit and must
sort — dpkg compares it numerically, so every later commit is an upgrade, which a bare sha would not be.
Environment overrides: `VERSION`, `REVISION`, `OUT_DIR`, and `PLATFORM` (e.g. `linux/arm64`, needs qemu — the
package's `Architecture:` comes from `dpkg --print-architecture` inside the build, so it always matches what was
actually compiled).

The package ships `/usr/bin/shoplanner`, `/usr/bin/shoplannerctl`, `config/systemd/shoplanner.service`,
`config/backend.yml` as a conffile at `/etc/shoplanner/backend.yml`, and `generate-key.sh`. `go generate`/swag
are *not* run — `docs/` and every `*.gen.go`/`sqlgen/` file is committed.

The unit uses `DynamicUser=yes`, so the owning UID only exists while the service runs. That is why the ECDSA
signing key is created by an `ExecStartPre` into `StateDirectory=` (`/var/lib/shoplanner/jwt-private.pem`) rather
than by `postinst`: `ConfigurationDirectory=` stays root-owned under `DynamicUser`, so a key in `/etc` would be
unreadable to the service. `purge` deletes `/var/lib/shoplanner`, taking the database and the key with it.

Code generators are Go tools declared in `go.mod` (`tool` directives) and invoked through Python shims in `tools/`,
so `python3` is also required for `task generate`:

- `tools/goenum.py` — runs `go-enum` on files carrying `//go:generate python $GOENUM` when the source or helper is
  newer than the output (or the output is missing). Triggered by `// ENUM(...)` comments above an integer type (see
  `internal/backend/list/model.go`). Output: `*.enum.gen.go` — generated, never edit.
- `tools/openapi3conv` — Go program (`go run ./tools/openapi3conv -in docs/swagger.json -out
  cmd/shoplannerctl/openapi3.gen.json`), run by `task generate` right after swag: Swagger 2 → OpenAPI 3 for the
  shoplannerctl CLI. See the shoplannerctl section.
- `tools/task_why.py` — not a generator: explains a Task target's up-to-date verdict, which `task --status`
  only reports as a yes/no. It expands the target's `sources`/`generates` globs and prints what each matched,
  and diffs source hashes against a snapshot in `.task/why/` to name the files that changed (`-n` inspects
  without updating the snapshot). A `generates` glob matching **nothing** makes Task rerun the target on every
  invocation regardless of checksums — that is what it flags first.
- `tools/sqlc_helper.py` — when any input (`schema.sql`, `query.sql`, the shared config or helper) is newer than its
  `sqlgen/*.go` outputs, copies `config/sqlc.yaml` into the repo package, runs `sqlc generate`, deletes the copy.
  Missing outputs also trigger generation; up-to-date packages are skipped. Triggered by
  `//go:generate python $SQLC_HELPER` in every repo package; each gets its own `sqlgen/`. The sqlc engine is `sqlite`,
  which has no `:copyfrom` — bulk inserts are plain `:exec` queries in a loop inside a transaction (see
  `shopmap/repo/sqlite.go`).

  Two sqlc limitations shape the code. It generates **nothing** for a `CREATE INDEX` statement, so every unique
  index is additionally spelled out as a `createIndexQuery` const next to the repo and executed with a raw
  `ExecContext`; the statement is duplicated in `schema.sql` so that file stays the whole schema. And it types a
  column without `NOT NULL` as `sql.Null*` even when nothing ever writes a NULL there, which the `overrides` block
  in `config/sqlc.yaml` pins back to plain Go types — that file is copied into every package, so the overrides are
  the union across all of them.

Both shims depend on env vars exported by `taskfile.yml` (`PROJECT_ROOT`, `GOENUM`, `SQLC_HELPER`), so run generation
via `task generate`, not bare `go generate`.

## shoplannerctl (`cmd/shoplannerctl`)

The command-line client of the HTTP API, shipped in the same package as the server. It is an embedded
[restish](https://github.com/rest-sh/restish) v2: every operation of the API becomes a root command named after
its `operationId` (`shoplannerctl product-list-get`, `shoplannerctl user-register login: alice, password: secret`;
`--help` on any of them lists its body fields). There are no `db` commands and nothing opens the SQLite file.

```bash
SHOPLANNER_URL=http://host:3000/api/v1 shoplannerctl product-list-get
shoplannerctl product-list-create title: Продукты
shoplannerctl watch <list-id>   # stream list events (WebSocket), one JSON object per line
shoplannerctl logout            # forget the cached tokens for the server
```

- **Spec pipeline.** `task generate` runs swag (`docs/swagger.json`, Swagger 2), then `tools/openapi3conv`
  (thin wrapper over `internal/openapi3conv`) converts it to OpenAPI 3 as `cmd/shoplannerctl/openapi3.gen.json`,
  which is `//go:embed`ded (`spec.go`) and written into the cache dir at start so restish can load it. Generated
  and committed — never edit; the deb build runs no generators. The converter never invents responses (an
  operation without any makes it fail), marks `product-list-events` (the WebSocket) `x-cli-ignore`, and gives
  public operations (`auth-login`, `auth-refresh`, `user-register`) no `security`. JSON bodies need
  `@Accept json` on the swag annotation, otherwise the spec has `*/*` media types and restish cannot build a body.
- **Server URL.** `SHOPLANNER_URL` (or `--base-url` on `watch`/`logout`), default `http://localhost:3000/api/v1`.
  `shoplannerctl.ResolveBaseURL` turns it into the API root: a URL with no path (`http://host:3000`) gets the
  embedded spec's `servers[0].url` (`/api/v1`) appended, any other path is kept. restish, the auth handler,
  `watch` and `logout` all get that API root, so `/api/v1` appears exactly once either way — restish resolves
  the spec's relative server against it to the same path. `cmd/shoplannerctl/main_test.go` runs the built
  binary against an `httptest` server with both forms.
- **Config and cache.** If unset, `RSH_CONFIG_DIR` defaults to `<UserConfigDir>/shoplannerctl` and
  `RSH_CACHE_DIR` to `<UserCacheDir>/shoplannerctl` (`~/.config/shoplannerctl`, `~/.cache/shoplannerctl`), so it
  never mixes with a personal restish install. Tokens live in restish's token cache (`<RSH_CONFIG_DIR>/tokens.cbor`)
  under the key `shoplannerctl|<api root>`; the password is never stored, and the handler declares only `login`
  as a profile parameter so restish's configure flow cannot ask for one and save it.
- **Auth.** `internal/shoplannerctl/ctlauth` is a restish auth handler named `shoplanner`: it logs in on first
  use (prompting for login/password — restish prompts need a terminal: with piped stdin and no `/dev/tty` they fail
  with `unexpected EOF reading prompt`, so log in once interactively; only `watch` reads piped lines), refreshes with
  the refresh token, takes expiry from the JWT `exp` (30s skew), and on a 401 forces a refresh/login via restish's
  `ForceCapable`. A refresh falls back to the login prompt only when the server answered it with a non-200
  status; an unreachable server or a cancelled command is returned as an error. It is bound to the spec's
  `ApiKeyAuth` security requirement through the profile's `Credentials`, **not** the profile's `Auth` — profile
  auth would apply to every operation without an explicit `security: []` and make `user-register` prompt for a
  login.
- **Server status codes the client relies on.** Token failures in `JWTMiddleware` (expired, foreign, missing
  `Bearer `), a bad refresh token and bad login credentials answer `401`; the role middleware stays `403`.
  Tokens are still stateless, so the server's `Logout` is a no-op: `shoplannerctl logout` only drops the local cache.
- **DELETE with a body.** `product-list-delete-products` sends its body with DELETE; restish does this fine.

## Runtime configuration

Two separate sources, both required:

- **YAML file** (`--config`, default `/etc/backend.yaml`; repo copy at `config/backend.yml`) — listener host/port/net
  and JWT token lifetimes. Parsed by `internal/backend/config.ParseConfig`.
- **Environment** — `DB_PATH` (SQLite file) and `AUTH_PRIVATE_KEY` (a *path* to a PEM file holding a PKCS#8 ECDSA
  private key, despite the name). Parsed by `config.ParseEnv`. `LOG_NO_SYSLOG=1` sends logs to stderr instead of
  syslog (see `cmd/backend/logger_syslog.go` / `logger_windows.go`, split by build tag).

`internal/backend/config/config.go` and `config/systemd/shoplanner.service` are the authority on what is actually
read at startup.

## Architecture

Single Gin HTTP server, `cmd/backend/main.go`, which is the only wiring point. Repos, services and REST handlers
are wired with [samber/do v2](https://github.com/samber/do), grouped per domain:

- every `repo`, `service` and `api` package has a `Register(do.Injector)` that `do.Provide`s a lazy constructor
  (`auth/provider` too, for the JWT `TokenEncoder`);
- every domain has `internal/backend/<domain>/structure`, whose `Register` calls those of its own layers (and, for
  `user`, provides the password hasher as `service.HashMaster`) — `main` calls one `structure.Register` per domain;
- `main` supplies the leaf values with `do.ProvideValue` (`context.Context`, `*sql.DB`, `*bd.DB`, `zerolog.Logger`,
  `*ecdsa.PrivateKey`, `authService.Options`, `authAPI.Public`), then builds each REST handler through a local
  `invoke[T]` helper that `Fatal`s on error.

Adding a domain means `Register`s in its layers, a `structure` package, and the `structure.Register` and
`invoke` calls in `main`.

Conventions of the wiring:

- A repo provides itself **as its consumer's interface** — `do.Provide(i, func(…) (service.Repo, error))` — so
  repo packages import their own `service` package for the `Repo` type (never the other way round).
- Dependencies are resolved with `do.MustInvoke[T]` by exact type: `Repo`, `zerolog.Logger`, and cross-domain
  services by their concrete type (`*userservice.Service`). Not `MustInvokeAs`: it returns the *first* registered
  service implementing an interface in map-iteration order, and e.g. shopmap's `userService` (`GetByID`) is
  implemented by both the user service and the user repo.
- A handler's provider **mounts its routes** — `api.Register` provides the `*Handler` that `RegisterREST` returns
  after registering them — so a route exists only once `main` has invoked its handler.
- Everything is lazy: invoking a handler builds its service and repo, and a repo creates its tables when it is
  built. Construction order still matters — `user` first, because the member tables of `favorite` and `list`
  declare foreign keys against `users` — and it is fixed by the order of the `invoke` calls in `main`.
- `RegisterREST`/`NewRepo`/`NewService` stay as plain constructors, so tests can build any layer without do.

Each domain under `internal/backend/<domain>/` follows the same four-part layout:

- `model.go` — domain types, enums (`// ENUM(...)`), invariants. Package name is the bare domain (`list`, `user`).
- `repo/` — persistence: sqlc-generated queries over `database/sql`, in `sqlite.go`. Repos create their own
  tables at construction time from the `Init*` queries in their `schema.sql`, so there are no migration files
  and every `CREATE TABLE` is `IF NOT EXISTS`.

  A repo only owns the tables in its own `schema.sql`. When one domain needs to read another's rows — `list` and
  `favorite` both embed products, `list` members carry a login — it calls an exported loader on the owning
  package: `productRepo.Load(ctx, db, ids, LoadOptions{…})` and `userRepo.LoadLogins(ctx, db, ids)`. Both take a
  `sqlgen.DBTX` rather than a `*sql.DB`, which is what lets the caller pass its own `*sql.Tx` and read everything
  inside one transaction. That is the replacement for GORM's nested `Preload`s, and `LoadOptions` exists because
  the read paths genuinely differ: a list state's product is loaded with its category and forms, its *replacement*
  product without forms, and the favorites write path loads products bare.
- `service/` — business logic. Services declare the repo interface they need *locally* (consumer-side interfaces,
  e.g. `type Repo interface {...}` in `list/service/service.go`); it is exported only so the repo's `Register` can
  provide itself under that type. Repos import services for nothing else.
- `api/` — Gin handlers, one `RegisterREST(group, service, log)` per domain.

Auth is layered by route group, both in `auth/api/register.go`: `authAPI.Public` is `/api/v1` (main provides it
from `swaggerAPI.Init`), `authAPI.Protected` is a `""` subgroup of it carrying `JWTMiddleware`. `auth` and `user`
mount on `Public` (and put the middleware on their own private routes), every other domain on `Protected`. A
subgroup rather than `Use()` because with lazy handlers the registration order is not something to rely on.
Handlers read the caller via `authAPI.GetUserID(ctx)`, which the middleware puts in the Gin context. Access/refresh tokens are ES256
JWTs (`auth/provider/jwt.go`) and are fully stateless: there is no token store, so `Logout` is a no-op and
issued tokens cannot be revoked before they expire. Every token failure in the middleware, a bad refresh token and
bad login credentials answer `401` (the role middleware answers `403`).

Real-time list updates: `list/service` keeps an in-memory `map[providerID]*eventProvider` of per-(user, list)
channels; mutations fan out `list.Event` values and `list/api/websocket.go` streams them over
`GET /api/v1/lists/:id/ws`. This state is process-local — the service is not horizontally scalable as written.

### Shared conventions (`pkg/`)

- `pkg/mysqlite` — maps `sqlite3.Error` constraint failures onto `myerr` sentinels (`GetType`,
  `IsUniqueViolation`, `IsForeignKeyViolation`). Use it wherever a driver error has to become a status code.
- `pkg/myerr` — the five sentinel errors (`ErrInvalidArgument`, `ErrNotFound`, `ErrAlreadyExists`, `ErrForbidden`,
  `ErrInternal`). Services wrap these with `fmt.Errorf("%w: ...")`; `pkg/api/rest/rerr.BaseHandler.HandleError`
  maps them to HTTP status codes. Return one of these from a service or the API will report 500.
- `pkg/api/rest/rerr` — embed `rerr.BaseHandler` in every handler struct for `HandleError`/`Decode`, and use
  `rerr.PathID[T]`/`rerr.QueryID[T]` for UUID params.
- `pkg/id` — `id.ID[T]` is a phantom-typed UUID; `pkg/date` does the same for `CreateDate[T]`/`UpdateDate[T]`.
  Cross-domain references are typed (`id.ID[user.User]`), so keep them typed rather than passing raw strings.
- Optional values use `mo.Option[T]` (`samber/mo`) in domain models, with `swaggertype`/`x-nullable` tags so Swagger
  still renders them. `samber/lo` is the standard slice-mapping helper.
- Logging is `zerolog`, passed down by value; each layer does `log.With().Str("component", "...").Logger()`.

### Swagger

Handlers carry `@Summary`/`@Router`/`@Security ApiKeyAuth` annotations; `task generate` regenerates `docs/`
(`docs.go`, `swagger.json`, `swagger.yaml` — generated, do not hand-edit). The UI is served at
`/api/v1/swagger/index.html`. The auth header is literally `Auth: Bearer <token>`, not `Authorization`.

## Regression suite (`internal/backend/functest`)

`internal/backend/functest` is a cross-domain functional suite written to make the GORM → sqlc migration
verifiable, and kept afterwards as the storage regression suite. It wires the whole backend minus HTTP exactly
as `cmd/backend/main.go` does — one `database/sql` handle over one temp SQLite file — and drives every service
against it. Nothing is mocked.

Two committed artifact sets under `testdata/` are the actual contract:

- `schema.sql` — the physical schema the repo constructors produce, regenerated with `task test:update`
  (`go test ./internal/backend/functest/ -update`) and **reviewed by hand**. There are no migration files in this
  project, so this snapshot is the only written-down description of the on-disk format. A diff means either the
  new schema is compatible with deployed files, or a migration is owed. `normalizeDDL` in `fixtures_test.go`
  strips identifier quoting, collapses whitespace and sorts constraint clauses, so the comparison is about
  structure rather than about which generator wrote the statement.
- `golden/*.json` — canonicalised snapshots of domain models, also regenerated by `-update`. UUIDs become
  `<uuid:N>` (stable per value, so relationships stay visible) and timestamps become `<ts>`. These catch what
  hand-written assertions miss: nil vs empty slice, `mo.None` vs `mo.Some("")`, a dropped association, a
  reordered collection.

- `legacy/gorm_v1.sql` is different in kind: a byte-exact dump of a database written by the **pre-migration**
  GORM code, and **frozen input that nothing regenerates**. `legacy_test.go` loads it and reads it back through
  the current services; that is what proves the sqlc code still reads data already on users' disks. The
  generator that produced it was deleted along with GORM on purpose — it drove the scenario through the repos,
  so keeping it would mean `-update` quietly replacing the evidence with a re-recording of current behaviour.
  Never hand-edit this file and never reintroduce a generator for it.

  It has one known flaw, deliberately left in place: it contains `CREATE UNIQUE INDEX idx_users_login`, which
  the GORM code never wrote — the dump was taken through a handle the sqlc user repo had already opened, and
  the repo creates that index. It is kept because a frozen file corrected on discovery is not frozen.

- `legacy/gorm_v1_dup_logins.sql` is the shape deployed files actually have, and is also frozen: `gorm_v1.sql`
  with that index line removed and two logins held by two accounts each. GORM's user model declared
  `Login string` with only a size tag, so `AutoMigrate` rebuilt `users` with **no uniqueness at all**, and
  production accumulated duplicates. `dedup_test.go` covers what that costs: `user/repo.NewRepo` cannot create
  the index and the server does not start. The `shoplannerctl db dedup-logins` command that once resolved this
  has been removed.

`TestLegacyAndFreshDatabasesHaveTheSameShape` compares a legacy database against a fresh one column by column
via `PRAGMA table_info`. `users` is the one accepted exception: GORM's `AutoMigrate` used to rebuild that table
with its `NOT NULL`s and its inline `UNIQUE` dropped, and `CREATE TABLE IF NOT EXISTS` cannot undo it — so
deployed files keep the loose shape while fresh ones get the strict sqlc DDL. They enforce the same constraints
only once `idx_users_login` exists, which the repo creates explicitly at boot.

Known bugs are covered by a pair of tests: `..._CurrentBehaviour` is green and pins today's behaviour, and
`..._Desired` is `t.Skip`ped with a pointer to its partner. When one gets fixed, the pair flips. Do not "fix" a
`_CurrentBehaviour` test to look correct — its whole job is to fail loudly if storage work changes it by accident.

## Linting

`.golangci.yml` enables a very large linter set (`exhaustruct`, `wrapcheck`, `err113`, `gochecknoglobals`, `mnd`,
`lll` at 120 chars, …). Practical consequences when writing code here:

- `exhaustruct` — struct literals must list every field, which is why zero-valued fields are spelled out explicitly
  throughout the codebase. Match that style.
- `wrapcheck` — wrap every error crossing a package boundary with `fmt.Errorf(...: %w)`.
- `err113` — no dynamic `errors.New` at call sites; define sentinels or wrap `myerr` values.
- `nolintlint` requires an explanation comment on `//nolint` directives (except `funlen`, `gocognit`, `lll`).
- `testpackage` — tests live in `package <pkg>_test`; existing tests use `stretchr/testify` suites.
- On `_test.go` the following are switched off: `bodyclose`, `cyclop`, `dupl`, `err113`, `exhaustruct`, `funlen`,
  `gochecknoglobals`, `goconst`, `gosec`, `maintidx`, `mnd`, `noctx`, `wrapcheck`. `exhaustruct` in particular
  would otherwise force every nested field of `list.ProductList` to be spelled out in each fixture.

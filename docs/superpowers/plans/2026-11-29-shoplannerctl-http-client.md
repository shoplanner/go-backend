# shoplannerctl HTTP client Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reincarnate `cmd/shoplannerctl` as an HTTP client whose commands are derived from the API spec via restish.

**Architecture:** swag keeps producing Swagger 2 (`docs/swagger.json`); a Go converter (`tools/openapi3conv`, logic in
`internal/openapi3conv`) turns it into OpenAPI 3.0 at `cmd/shoplannerctl/openapi3.gen.json`, which the binary embeds
and hands to an embedded restish runtime. A custom restish auth handler logs in / refreshes and sets
`Auth: Bearer …`; two hand-written commands (`watch`, `logout`) are dispatched before restish. Small server fixes make
the spec correct and make auth failures return 401.

**Tech Stack:** Go 1.25, `github.com/getkin/kin-openapi` (v0.153.0), `github.com/rest-sh/restish/v2` (v2.3.0),
`github.com/gorilla/websocket` (already in go.mod), gin, testify.

**Spec:** `docs/superpowers/specs/2026-11-29-shoplannerctl-http-client-design.md`

**Workspace:** the user has staged, uncommitted work on `refactor/samber-do`. Execute in a git worktree on a new
branch `feat/shoplannerctl-http` created from `HEAD` (superpowers:using-git-worktrees) so that work is never swept
into these commits. Never `git add -A`; add the files each task names.

## Global Constraints

- Only an HTTP client: no `db` commands, no `dedup-logins`, no `userdedup`.
- Server changes are limited to: swag annotations, and auth status codes in `internal/backend/auth/api`.
- Token failures in `JWTMiddleware.Middleware()` (expired, invalid/foreign, missing `Bearer `) → `401`;
  `NewRoleMiddleware` stays `403`; `Refresh` with expired/invalid refresh token → `401`; `Login` with bad creds → `401`.
- Auth header is literally `Auth: Bearer <token>`.
- Default base URL `http://localhost:3000/api/v1`; overridable by env `SHOPLANNER_URL` (my call: one env var used by
  restish config, `watch` and `logout` alike).
- Converter never invents responses: an operation without responses must make conversion fail.
- `product-list-events` (WebSocket) gets `x-cli-ignore: true`.
- Generated output (`docs/*`, `cmd/shoplannerctl/openapi3.gen.json`) is committed; the deb build runs no generators.
- restish config/cache must not mix with a personal restish install: if unset, set `RSH_CONFIG_DIR` to
  `<os.UserConfigDir()>/shoplannerctl` and `RSH_CACHE_DIR` to `<os.UserCacheDir()>/shoplannerctl` before
  `restish.New()`.
- Password is never stored; only tokens (in restish's token cache).
- Project lint rules apply (`exhaustruct`, `wrapcheck`, `err113`, `lll` 120, `testpackage`): tests are in
  `package <pkg>_test`, sentinel errors instead of dynamic `errors.New`.

## Review Focus

1. Server signing key regenerated → cached access token now gets 401 → handler must refresh/login, not loop or keep
   failing. (Task 4: `TestAuthenticate_Force_IgnoresCachedAccess`, Task 2: foreign-key token → 401.)
2. Wrong password at the login prompt → clear error, nothing cached, next command prompts again.
   (Task 4: `TestAuthenticate_LoginRejected_ReturnsError`.)
3. Unauthenticated operations (`auth-login`, `auth-refresh`, `user-register`) must not trigger the login prompt —
   they must carry no `security` after conversion. (Task 3: `TestConvert_PublicOperationsHaveNoSecurity`.)
4. Request URL must be `<base>/api/v1/<path>` exactly once — no missing or doubled `/api/v1`.
   (Task 3 asserts `servers[0].url == "/api/v1"`; Task 6 manual check against `task run`.)
5. Server closes the WebSocket (list deleted, server restart) → `watch` exits with an error, not hang.
   (Task 5: `TestWatch_ServerClose_ReturnsError`.)

---

### Task 1: Correct swag annotations

**Files:**
- Modify: `internal/backend/favorite/api/rest.go:49`
- Modify: every handler in `internal/backend/*/api/*.go` whose operation has no `@Success`
- Regenerate: `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`
- Also commit: `docs/superpowers/specs/2026-11-29-shoplannerctl-http-client-design.md`,
  `docs/superpowers/plans/2026-11-29-shoplannerctl-http-client.md`

**Interfaces:**
- Produces: `docs/swagger.json` in which every operation has ≥1 response and `get-favorite-list-id` has `id` as a
  `path` parameter. Task 3 depends on this.

- [ ] **Step 1: Write the failing check**

```bash
python3 - <<'EOF'
import json, sys
d = json.load(open('docs/swagger.json'))
bad = [o['operationId'] for p in d['paths'].values() for o in p.values() if not o.get('responses')]
fav = d['paths']['/favorite/id/{id}']['get']['parameters']
ok_fav = any(x['name'] == 'id' and x['in'] == 'path' for x in fav)
print('no responses:', bad); print('favorite id in path:', ok_fav)
sys.exit(1 if bad or not ok_fav else 0)
EOF
```

- [ ] **Step 2: Run it, expect FAIL** — lists 27 operation ids, `favorite id in path: False`.

- [ ] **Step 3: Fix annotations**
  - `@Param id query string true "id of favorites list"` → `@Param id path string true "id of favorites list"`.
  - For each operation without `@Success`: add `@Success <code> {object|array} <Type>` matching the handler's success
    write (`c.JSON(http.StatusOK, x)` → type of `x`; `c.Status(200)` / no body → bare `@Success 200`). Use the
    package-qualified type name swag already uses in `docs/swagger.json` definitions.

- [ ] **Step 4: Regenerate** — `go tool github.com/swaggo/swag/cmd/swag init -g cmd/backend/main.go`
  (or `task generate`). Run the Step 1 check: expect exit 0. `go build ./...` passes.

- [ ] **Step 5: Commit**

```bash
git add internal/backend/*/api/*.go docs/docs.go docs/swagger.json docs/swagger.yaml docs/superpowers
git commit -m "fix(api): correct swag annotations for favorites id param and missing responses"
```

---

### Task 2: Auth failures return 401

**Files:**
- Modify: `internal/backend/auth/api/middleware.go` (`Middleware()`)
- Modify: `internal/backend/auth/api/rest.go` (`Login`, `RefreshToken`, their annotations)
- Test: `internal/backend/auth/api/middleware_test.go`, `internal/backend/auth/api/rest_test.go`
- Regenerate: `docs/*`

**Interfaces:**
- Consumes: `service.New(log, users, encoder, service.Options)`, `provider.NewJWT(*ecdsa.PrivateKey)`,
  `api.NewAuthMiddleware`, `api.RegisterREST`.
- Produces: HTTP contract Task 4 relies on: token problems → `401`; refresh/login failure → `401`.

Test fixtures: generate a P-256 key with `ecdsa.GenerateKey(elliptic.P256(), rand.Reader)`; mint tokens via
`provider.NewJWT(key).EncodeAccessToken/EncodeRefreshToken` with `Expires` in past/future; a "foreign" token is minted
with a second key. `users` is a test stub implementing `ValidatePassword`/`GetByID` (unexported interface, exported
methods). Router: `gin.New()`, group `/api/v1`, `RegisterREST`, plus a protected `GET /api/v1/ping` behind
`Middleware()` returning 200.

- [ ] **Step 1: Write failing tests**
  - `TestMiddleware_ExpiredToken_Returns401`
  - `TestMiddleware_ForeignKeyToken_Returns401`
  - `TestMiddleware_MissingBearer_Returns401` (header `Auth: abc`)
  - `TestMiddleware_ValidToken_Passes` (200)
  - `TestRoleMiddleware_InsufficientRole_Returns403` (pins unchanged behaviour)
  - `TestRefresh_ExpiredToken_Returns401`, `TestRefresh_ForeignToken_Returns401`
  - `TestLogin_BadCredentials_Returns401` (stub `ValidatePassword` returns `myerr.ErrForbidden`)

- [ ] **Step 2: Run** `go test ./internal/backend/auth/api/ -v` — expect the 401 tests FAIL (got 410/403/400), the
  valid/role tests PASS.

- [ ] **Step 3: Implement** — replace the status codes per Global Constraints; the missing-`Bearer` branch writes 401
  directly instead of `HandleError`. Remove `Login`'s `ErrTokenExpired` branch (login never decodes a token). Add
  `@Failure 401` to `auth-login`, `auth-refresh`, `auth-logout`. Regenerate docs.

- [ ] **Step 4: Run** `go test ./internal/backend/auth/api/ -v` — all PASS; `go test ./...` PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/backend/auth/api docs/docs.go docs/swagger.json docs/swagger.yaml
git commit -m "fix(auth): answer 401 for expired, invalid and missing tokens"
```

---

### Task 3: Swagger 2 → OpenAPI 3 converter

**Files:**
- Create: `internal/openapi3conv/convert.go`
- Create: `tools/openapi3conv/main.go`
- Test: `internal/openapi3conv/convert_test.go`
- Modify: `taskfile.yml` (`generate`), `go.mod`/`go.sum` (`github.com/getkin/kin-openapi v0.153.0`)
- Generate: `cmd/shoplannerctl/openapi3.gen.json`

**Interfaces:**
- Produces: `func Convert(swagger2 []byte) ([]byte, error)` in package `openapi3conv`;
  `var ErrNoResponses` (sentinel, wrapped with the operation id).
- Produces: `cmd/shoplannerctl/openapi3.gen.json` — Task 5 embeds it.
- CLI: `go run ./tools/openapi3conv -in docs/swagger.json -out cmd/shoplannerctl/openapi3.gen.json`.

Approach: `json.Unmarshal` into `openapi2.T` → `openapi2conv.ToV3` → before conversion fail with `ErrNoResponses` if
any operation lacks responses → set `servers = [{url: basePath}]` (`/api/v1`) → `op.Extensions["x-cli-ignore"]=true`
for `product-list-events` → `doc.Validate(ctx)` → `json.MarshalIndent(doc, "", "  ")` + trailing newline.

- [ ] **Step 1: Write failing tests** (input: `os.ReadFile("../../docs/swagger.json")`)
  - `TestConvert_RealSpecIsValidOpenAPI3`: output loads with `openapi3.NewLoader().LoadFromData` and
    `doc.Validate(ctx)` returns nil; `doc.OpenAPI` starts with `"3.0"`.
  - `TestConvert_KeepsAllOperations`: 32 distinct operation ids, equal to the set in the input.
  - `TestConvert_IgnoresWebSocketOperation`: `product-list-events` has `Extensions["x-cli-ignore"] == true`.
  - `TestConvert_ProtectedOperationsRequireApiKey`: `product-list-get` security contains `ApiKeyAuth`; the
    `ApiKeyAuth` scheme is `apiKey`, `in: header`, `name: Auth`.
  - `TestConvert_PublicOperationsHaveNoSecurity`: `auth-login`, `auth-refresh`, `user-register` have nil/empty
    security and the doc has no global security.
  - `TestConvert_ServerIsBasePath`: `servers[0].url == "/api/v1"`.
  - `TestConvert_IsDeterministic`: two conversions are byte-equal.
  - `TestConvert_OperationWithoutResponses_Fails`: minimal inline Swagger 2 doc with one op and empty responses →
    `errors.Is(err, openapi3conv.ErrNoResponses)`.

- [ ] **Step 2: Run** `go test ./internal/openapi3conv/ -v` — FAIL (package missing).

- [ ] **Step 3: Implement** `Convert` and the thin `main` (flags `-in`, `-out`; writes file, exits 1 on error).
  Add to `taskfile.yml` `generate.cmds` after `swag init`:
  `go run ./tools/openapi3conv -in docs/swagger.json -out cmd/shoplannerctl/openapi3.gen.json`, and add
  `cmd/shoplannerctl/openapi3.gen.json` to `generate.generates`.

- [ ] **Step 4: Run** tests — PASS. Run the converter to produce `cmd/shoplannerctl/openapi3.gen.json`; run it again,
  `git diff --exit-code cmd/shoplannerctl/openapi3.gen.json` → no diff.

- [ ] **Step 5: Commit**

```bash
git add internal/openapi3conv tools/openapi3conv taskfile.yml go.mod go.sum cmd/shoplannerctl/openapi3.gen.json
git commit -m "feat(tools): convert swagger 2 spec to openapi 3 for the cli"
```

---

### Task 4: restish auth handler

**Files:**
- Create: `internal/shoplannerctl/ctlauth/handler.go`, `internal/shoplannerctl/ctlauth/jwt.go`
- Test: `internal/shoplannerctl/ctlauth/handler_test.go`
- Modify: `go.mod`/`go.sum` (`github.com/rest-sh/restish/v2 v2.3.0`)

**Interfaces:**
- Consumes: `github.com/rest-sh/restish/v2/auth`: `Handler`, `Param`, `AuthContext`, `TokenStore`, `CachedToken`,
  `ForceCapable`.
- Produces (package `ctlauth`):
  - `const HandlerName = "shoplanner"`
  - `func New() *Handler` (clock `func() time.Time`, skew margin `30*time.Second`)
  - `func (h *Handler) Parameters() []auth.Param` → `login` (optional, prompted if absent), `password`
    (`Secret: true`, never read from config — always prompted).
  - `func (h *Handler) Authenticate(ctx context.Context, req *http.Request, ac auth.AuthContext) error`
  - `func (h *Handler) SupportsForce()`
  - `func (h *Handler) Token(ctx context.Context, ac auth.AuthContext) (string, error)` — returns a usable access
    token (shared by `Authenticate` and `watch`).
  - `func CacheKey(baseURL string) string` → `"shoplannerctl|" + strings.TrimRight(baseURL, "/")`. The handler always
    uses this key, **not** `ac.CacheKey`, so `watch`/`logout` can find the token without restish internals.
  - `var ErrLoginRejected` (sentinel).

Flow of `Token`: cached entry (key `CacheKey(ac.BaseURL)`) with access `exp` > now+skew and `!ac.Force` → use it;
else if refresh `exp` > now+skew → `POST {BaseURL}/auth/refresh` `{"refresh_token":…}`; on non-200 or no refresh →
login: `ac.Params["login"]` or `ac.Prompter.Prompt("login")`, `ac.Prompter.PromptSecret("password")`,
`POST {BaseURL}/auth/login` `{"login":…,"password":…}`; non-200 → `ErrLoginRejected` (nothing cached). Store
`auth.CachedToken{AccessToken, RefreshToken, TokenType: "Bearer", Expiry: <access exp>}`. Expiries come from the JWT
`exp` claim, decoded without verification (`jwt.go`: `func expiry(token string) (time.Time, error)`) — ignore
`TokenResponse.expires`. Use `ac.HTTPClient`.

Test fixtures: in-memory `TokenStore` map; fake `Prompter` recording calls; `httptest.Server` counting hits on
`/api/v1/auth/login` and `/api/v1/auth/refresh`; tokens are `base64url(header).base64url({"exp":N}).sig`.

- [ ] **Step 1: Write failing tests**
  - `TestAuthenticate_NoCache_LogsIn`: 1 login hit, password prompted once, `req.Header.Get("Auth") == "Bearer "+access`,
    store has the token under `CacheKey(base)`.
  - `TestAuthenticate_FreshCache_NoNetwork`: 0 hits, 0 prompts.
  - `TestAuthenticate_ExpiredAccess_Refreshes`: 1 refresh hit, 0 login hits, 0 prompts, new token stored.
  - `TestAuthenticate_RefreshRejected_FallsBackToLogin`: refresh returns 401 → 1 login hit.
  - `TestAuthenticate_Force_IgnoresCachedAccess`: fresh cache + `ac.Force=true` → refresh hit.
  - `TestAuthenticate_LoginRejected_ReturnsError`: login returns 401 → `errors.Is(err, ctlauth.ErrLoginRejected)`, store
    empty.
  - `TestAuthenticate_LoginFromParams_NotPrompted`: `ac.Params["login"]="bob"` → `Prompt("login")` not called, request
    body has `"login":"bob"`.

- [ ] **Step 2: Run** `go test ./internal/shoplannerctl/ctlauth/ -v` — FAIL.

- [ ] **Step 3: Implement** per the interface above.

- [ ] **Step 4: Run** — PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/shoplannerctl/ctlauth go.mod go.sum
git commit -m "feat(shoplannerctl): restish auth handler with login, refresh and token cache"
```

---

### Task 5: `cmd/shoplannerctl` binary, `watch`, `logout`

**Files:**
- Create: `internal/shoplannerctl/specfile.go`, `internal/shoplannerctl/watch.go`
- Test: `internal/shoplannerctl/specfile_test.go`, `internal/shoplannerctl/watch_test.go`
- Create: `cmd/shoplannerctl/main.go`, `cmd/shoplannerctl/spec.go` (`//go:embed openapi3.gen.json`)

**Interfaces:**
- Consumes: `ctlauth.New`, `ctlauth.HandlerName`, `ctlauth.CacheKey`, `(*Handler).Token`; `openapi3.gen.json`.
- Produces (package `shoplannerctl`):
  - `func MaterializeSpec(dir string, spec []byte) (string, error)` — writes `<dir>/openapi3.json` only if content
    differs; returns the path.
  - `func Watch(ctx context.Context, baseURL, listID, token string, out io.Writer) error` — dials
    `ws(s)://…/lists/{listID}/ws` with header `Auth: Bearer <token>`, writes each text message as one line; returns
    nil on ctx cancel, an error on server close / dial failure.
  - `const DefaultBaseURL = "http://localhost:3000/api/v1"`, `func BaseURL() string` (env `SHOPLANNER_URL` or default).

`main.go`: set `RSH_CONFIG_DIR`/`RSH_CACHE_DIR` defaults (Global Constraints). If `os.Args[1]` is `watch` or `logout`,
run a small cobra command (`watch <list-id> [--base-url]`, `logout [--base-url]`) — `watch` builds an
`auth.AuthContext{BaseURL, TokenStore: auth.NewTokenCache(auth.DefaultTokenCachePath()), Prompter: <stdin prompter>,
HTTPClient: http.DefaultClient, …}` and calls `Token`, then `Watch` with `signal.NotifyContext`; `logout` deletes
`CacheKey(baseURL)` from that cache. Otherwise: `restish.New()`, `SetCommandName("shoplannerctl")`, description whose
long text mentions `watch`/`logout`, `SetVersion` from `debug.ReadBuildInfo`, `AddAuthHandler(ctlauth.HandlerName,
ctlauth.New())`, `SetDefaultConfig` with API `shoplanner` {`BaseURL: BaseURL()`, `SpecFiles: [MaterializeSpec(<cache
dir>, spec)]`, profile `default` with `Auth: {Type: "shoplanner"}`}, `SetCommandSurface{PromotedAPI: "shoplanner"}`,
`Run(os.Args)`.

- [ ] **Step 1: Write failing tests**
  - `TestMaterializeSpec_WritesOnce`: second call with same bytes leaves mtime unchanged.
  - `TestMaterializeSpec_RewritesOnChange`: different bytes → file content updated.
  - `TestWatch_StreamsEventsWithAuthHeader`: httptest + gorilla upgrader asserts `Auth: Bearer t`, sends two messages
    then waits; `Watch` with a ctx cancelled after two lines → `out` has exactly two lines, returns nil.
  - `TestWatch_ServerClose_ReturnsError`: server sends one message and closes → non-nil error.

- [ ] **Step 2: Run** `go test ./internal/shoplannerctl/ -v` — FAIL.

- [ ] **Step 3: Implement** `specfile.go`, `watch.go`, then `cmd/shoplannerctl`.

- [ ] **Step 4: Run** tests — PASS. `go build -o bin/shoplannerctl ./cmd/shoplannerctl`;
  `bin/shoplannerctl --help` lists `product-list-get`, `auth-login`, … and does **not** list `product-list-events`.

- [ ] **Step 5: Commit**

```bash
git add internal/shoplannerctl/specfile.go internal/shoplannerctl/watch.go internal/shoplannerctl/*_test.go \
  cmd/shoplannerctl/main.go cmd/shoplannerctl/spec.go
git commit -m "feat(shoplannerctl): embedded restish cli with watch and logout"
```

---

### Task 6: Build, packaging, docs, end-to-end check

**Files:**
- Modify: `taskfile.yml` (`build`: also `go build -ldflags="-w -s" -o bin/shoplannerctl ./cmd/shoplannerctl`, add
  `bin/shoplannerctl` to `generates`)
- Modify: `CLAUDE.md` — rewrite the `shoplannerctl` section: HTTP client via embedded restish, spec pipeline
  (swag → `tools/openapi3conv` → `cmd/shoplannerctl/openapi3.gen.json`), `SHOPLANNER_URL`, `watch`/`logout`, config in
  `~/.config/shoplannerctl`; drop `db dedup-logins`/`userdedup` text and the go-swagger CLI paragraph; add
  `tools/openapi3conv` to the generators list; note auth now answers 401.
- Check: `packaging/deb/Dockerfile` (already builds `./cmd/shoplannerctl`; adjust only if the build fails)

- [ ] **Step 1: Manual end-to-end against `task run`** (fresh `.dev/`), in another terminal:
  1. `bin/shoplannerctl user-register login: alice, password: secret` → 200.
  2. `bin/shoplannerctl product-list-get` → prompts for password once, 200, and the server log shows path
     `/api/v1/lists` (not `/api/v1/api/v1/lists`, not `/lists`).
  3. Same command again → no prompt.
  4. `bin/shoplannerctl product-list-create title: Продукты` → 200 with the new list; note its id.
  5. `bin/shoplannerctl watch <id>` in a third terminal → no prompt (shares the cache); a
     `product-list-add-products` call shows an event line.
  5a. A DELETE with a body (`product-list-delete-products <id>` with a product id) → 200 and the product is gone;
     if restish cannot send a DELETE body, record the workaround in CLAUDE.md.
  6. `bin/shoplannerctl logout`, then `product-list-get` → prompts again.
  7. Wrong password at the prompt → clear error, exit code ≠ 0.

- [ ] **Step 2: Full checks** — `go test ./... -race` PASS; `golangci-lint run` clean if installed
  (else `go vet ./...`); `task package:deb` builds and `dpkg -c dist/*.deb | grep usr/bin/shoplannerctl` matches
  (requires docker; if unavailable, say so in the hand-off rather than skipping silently).

- [ ] **Step 3: Commit**

```bash
git add taskfile.yml CLAUDE.md packaging/deb/Dockerfile
git commit -m "build(shoplannerctl): build, package and document the http client"
```

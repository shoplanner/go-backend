# shoplannerctl — HTTP-клиент, генерируемый из API

Дата: 2026-11-29. Статус: черновик, ждёт одобрения.

## Зачем

`cmd/shoplannerctl` был удалён в `17dc847` (вместе с `dedup-logins`, `userdedup` и `functest`). Нужна его
реинкарнация — но **только как HTTP-клиент** к работающему бэкенду. Команды CLI должны выводиться из API, а не
писаться руками: появился или поменялся endpoint → `task generate` → CLI уже умеет с ним работать.

Ранее рассмотренный `swagger generate cli` (go-swagger) не взят: ~126 сгенерированных файлов, go-openapi/viper в
прямых зависимостях и тела запросов JSON-строками (`--opts '{"title":"…"}'`).

## Цели

- Каждая HTTP-операция из `docs/swagger.json` доступна как команда `shoplannerctl <operationId>`.
- Тела запросов задаются удобно (shorthand restish: `shoplannerctl product-list-create title: Продукты`), а не
  JSON-строкой.
- Аутентификация прозрачная: логин/пароль спрашиваются один раз, токены кэшируются и обновляются через
  `/auth/refresh`; заголовок — нестандартный `Auth: Bearer <token>`.
- Спека зашита в бинарь: CLI всегда соответствует версии бэкенда, из которой собран, и работает без доступа к
  `/swagger`.
- Стрим событий списка (`GET /lists/{id}/ws`) — отдельная ручная команда `shoplannerctl watch <list-id>`.
- `task package:deb` снова собирается (сейчас `packaging/deb/Dockerfile:40` ссылается на несуществующий
  `./cmd/shoplannerctl`).

## Не цели

- `db dedup-logins` и любые команды, работающие с SQLite напрямую, — не возвращаются.
- Свой UX поверх операций (человекочитаемые команды вроде `list add-product`) — не делаем; интерфейс — тот, что
  даёт restish.
- Перевод сервера на OpenAPI 3 / swag v2 / spec-first — не делаем. Сервер трогаем только точечно (см. §0):
  исправление swag-аннотаций и коды ответа auth-middleware.

## Анти-цели (провал, даже если «работает»)

- Ручное поддержание списка команд/флагов в Go-коде — тогда это не «генерится по API».
- CLI, который при каждом запуске ходит на сервер за спекой, или ломается, если сервер другой версии.
- Конфиг/токены shoplannerctl, смешанные с личным конфигом `restish` пользователя, если он у него установлен.

## Ограничения (проверено)

- restish v2.3.0 **отвергает Swagger 2.0**: `"Swagger/OpenAPI 2.0 is not supported; Restish requires OpenAPI 3.x"`
  (`internal/spec/openapi.go:64`). Шаг конвертации 2→3 обязателен.
- swag v2 (OpenAPI 3.1) до сих пор `v2.0.0-rc6`; поэтому спеку 3.0 получаем конвертацией, а не из swag.
- Публичный API restish (`restish.go`): `New`, `SetCommandName`, `SetCommandDescription`, `SetVersion`,
  `SetDefaultConfig`, `SetCommandSurface{PromotedAPI}`, `AddAuthHandler`, `AddLoader`, `Run(args)`.
  **Нет способа добавить свою cobra-команду в дерево restish.**
- `APIConfig.SpecFiles` принимает только пути/URL, не байты — встроенную спеку придётся материализовать в файл.
- Публичный `auth.Handler`: `Parameters() []Param`, `Authenticate(ctx, *http.Request, AuthContext) error`;
  `AuthContext` даёт `TokenStore`, `Prompter`, `Params`, `HTTPClient`, `BaseURL`, `CacheKey`. Интерфейс
  `ForceCapable` → restish повторяет запрос после 401 с `Force=true`.
- В спеке нет `host`; `basePath: /api/v1`; `securityDefinitions.ApiKeyAuth` = apiKey в заголовке `Auth`.
- Дефолтный порт сервера — 3000 (`config/backend.yml`).
- Проектные правила: `CGO` не нужен клиенту, но линтеры (`exhaustruct`, `wrapcheck`, `err113`, `lll` 120)
  применяются; генерируемые файлы коммитятся (deb-сборка не запускает генераторы); генераторы — Go-тулы, вызываемые
  из `task generate`.

## Рассмотренные подходы

**Источник OpenAPI 3:**

| Вариант | Итог |
|---|---|
| **A. swag v1 → Swagger 2 → kin-openapi `openapi2conv.ToV3`** | **Выбран.** Зрелая библиотека, сервер не трогаем, ложится в паттерн генераторов `tools/`. Цена — второй файл спеки и разовая ручная сверка результата. |
| B. swag v2 `--v3.1` | Отклонён: RC, от него зависят Swagger UI и `docs.go` сервера; 3.1 хуже поддерживается генераторами. |
| C. остаться на 2.0 | Отклонён: совместим только с go-swagger. |

**Генерация CLI:**

| Вариант | Итог |
|---|---|
| go-swagger `generate cli` | Отклонён ранее (объём, JSON-строки). |
| **restish как библиотека** | **Выбран.** Команды строятся из спеки в рантайме, shorthand-тела, форматирование/фильтрация вывода, профили, публичный интерфейс auth-хендлеров. Цена — тяжёлая зависимость и чужой UX. |
| climate | Отклонён: experimental без релизов, тела запросов — своими руками. |
| ogen/oapi-codegen + ручной cobra | Отклонён: генерируется только клиент, команды пишутся руками. |
| свой генератор поверх kin-openapi | Отклонён: максимум кода на поддержку. |

## Как устроено

### 0. Правки сервера (разрешены)

Спека и auth-middleware сейчас мешают генерации; чиним в источнике, а не латаем в конвертере.

- **Аннотации swag:**
  - `get-favorite-list-id` (`internal/backend/favorite/api/rest.go:49`): `@Param id query` → `@Param id path` —
    роут `/favorite/id/{id}`, хендлер читает `c.Param("id")`. Сейчас restish сделал бы `--id` и отправил
    буквальный `{id}`; Swagger UI сломан так же.
  - 27 из 32 операций не имеют `@Success`/`@Failure` — OpenAPI 3 требует хотя бы один ответ, `Validate` упадёт.
    Добавить корректный `@Success` (с типом тела, где оно есть) каждой операции. Конвертер **не** подставляет
    ответы-заглушки: если ответа нет, тест конвертера должен падать — это ловит будущие хендлеры без аннотаций.
- **Коды ответа авторизации** — restish повторяет запрос со свежими кредами (`ForceCapable`) только на **401**
  (`internal/cli/request_exec.go:350`, `internal/cli/api.go:1307`), а сервер отвечает 410/403:
  - `auth/api/middleware.go` `Middleware()`: истёкший access-токен (сейчас 410), невалидный/чужой токен
    (сейчас 403) и отсутствие `Bearer ` (сейчас 400 через `HandleError`) → **401 Unauthorized**.
  - `NewRoleMiddleware` остаётся **403** — это «аутентифицирован, но нельзя», семантически верно.
  - `auth/api/rest.go` `Refresh`: истёкший/невалидный refresh-токен (сейчас 410/403) → **401**, чтобы клиент
    однозначно понимал «нужен повторный login».
  - `Login` с неверными кредами — **моё решение:** тоже 401 (сейчас 403); ветку `ErrTokenExpired` в `Login`
    убрать или оставить — на усмотрение строителя, если она недостижима.
  - Аннотации этих ручек получают `@Failure 401`.
  - Это ломающее изменение для других клиентов, ожидающих 410; владелец сервера это разрешил.

### 1. Конвертация спеки — `tools/openapi3conv` (Go)

- Маленькая Go-программа (`package main`) в репозитории: читает `docs/swagger.json` (`openapi2.T`), конвертирует
  `openapi2conv.ToV3`, пишет OpenAPI 3.0 JSON.
- Пост-обработка в той же программе:
  - операции, которые restish обслужить не может, помечаются `x-cli-ignore: true` — сейчас это
    `product-list-events` (WebSocket);
  - `servers` выставляется так, чтобы пути операций резолвились относительно base URL с `/api/v1`
    (см. «оставлено строителю»).
- Вывод детерминированный (стабильный порядок ключей), чтобы `task generate` не давал шумных диффов.
- Подключается в `taskfile.yml` → `generate` после `swag init`; выход добавляется в `generates`.
- Результат коммитится (deb-сборка генераторы не запускает).

### 2. Бинарь — `cmd/shoplannerctl`

- `main.go` — свой тонкий cobra-корень (или ручной разбор `os.Args[1]`): если подкоманда — одна из ручных
  (`watch`), выполняет её; иначе отдаёт `os.Args` в `restish.Run`.
- restish настраивается так:
  - `SetCommandName("shoplannerctl")`, описание, `SetVersion` (версия из ldflags/`debug.ReadBuildInfo`);
  - `SetDefaultConfig`: одно API `shoplanner`, `BaseURL` по умолчанию `http://localhost:3000/api/v1`,
    `SpecFiles` → материализованная встроенная спека, дефолтный профиль с `Auth{Type: "shoplanner"}`;
  - `SetCommandSurface{PromotedAPI: "shoplanner"}` — операции прямо в корне: `shoplannerctl product-list-get`;
  - `AddAuthHandler("shoplanner", …)`.
- Спека встраивается через `//go:embed`; на старте записывается в пользовательский cache-каталог
  shoplannerctl, если содержимое отличается (по хешу), и этот путь передаётся в `SpecFiles`.
- Адрес другого сервера — через профили restish (`base_url` в профиле) и/или флаг/переменную окружения, которые
  предоставляет restish.

### 3. Аутентификация — `auth.Handler` «shoplanner»

- `Parameters()`: `login` (обязателен), `password` (секрет, не хранится в конфиге — спрашивается через `Prompter`).
- `Authenticate`:
  1. токен из `TokenStore` по ключу `CacheKey(BaseURL)` = `"shoplannerctl|"+baseURL` (не `ac.CacheKey` — он внутренний для restish, а `watch`/`logout` должны найти токен); если access-токен жив — `req.Header.Set("Auth", "Bearer "+token)`;
  2. если истёк, а refresh жив — `POST {BaseURL}/auth/refresh` с `api.RefreshRequest`;
  3. иначе — запросить пароль и `POST {BaseURL}/auth/login` (`auth.Credentials`);
  4. сохранить `access_token`, `refresh_token`, `expires` из `api.TokenResponse` в `TokenStore`.
- Реализует `ForceCapable`: при `Force=true` кэшированный access-токен игнорируется (refresh → login).
  Работает благодаря §0 (сервер отвечает 401). Плюс локальная проверка `expires` с запасом на рассинхрон часов,
  чтобы не тратить запрос на заведомо мёртвый токен.
- `api.TokenResponse.expires` — только для access-токена; срок refresh-токена брать из его JWT-claim `exp`.
- Операции без `security` (`auth-login`, `auth-refresh`, `user-register`) хендлер не должны требовать логина —
  проверить, что restish не вызывает auth для них.
- Существование `auth-logout`: сервер stateless, logout — no-op; локальный «выход» = очистка кэша токенов.
  Если restish не даёт такой команды из коробки, добавить ручную `shoplannerctl logout`.

### 4. `shoplannerctl watch <list-id>`

- Ручная команда: получает токен тем же механизмом (тот же `TokenStore`/хендлер), открывает WebSocket
  (`gorilla/websocket`, уже в `go.mod`) на `{BaseURL}/lists/{id}/ws` с заголовком `Auth: Bearer …` и печатает
  каждое `list.Event` одной JSON-строкой в stdout до Ctrl-C / закрытия соединения.

### 5. Сборка и упаковка

- `taskfile.yml`: `build` собирает и `bin/shoplannerctl`; `generate` вызывает конвертер.
- `packaging/deb/Dockerfile` уже ожидает `./cmd/shoplannerctl` — после появления пакета сборка снова проходит;
  проверить, что `objdump`-шаг (glibc-версия) не ломается для бинаря без cgo.
- `CLAUDE.md`: раздел `shoplannerctl` переписать — только HTTP-клиент, без `db`/dedup; убрать устаревшие
  упоминания `userdedup`/`functest`, относящиеся к CLI.

## Проверка

- Тесты сервера (`auth/api`): middleware отдаёт 401 на истёкший, невалидный и отсутствующий токен, 403 — на
  недостаточную роль; `Refresh` отдаёт 401 на истёкший/невалидный refresh.
- Тест конвертера: на текущем `docs/swagger.json` получается валидный OpenAPI 3 (kin-openapi `Validate`), все
  32 `operationId` на месте, `product-list-events` помечен `x-cli-ignore`, security-требование `ApiKeyAuth`
  сохранено.
- Тест auth-хендлера на `httptest.Server`: первый вызов → login; живой токен → без сети; истёкший → refresh;
  `Force` → игнор кэша; ответ 401 от сервера → повтор через refresh/login; заголовок именно `Auth`.
- Ручной сценарий против `task run`: `user-register` → любая защищённая операция (спрашивает пароль) → повторная
  (не спрашивает) → `product-list-create` с shorthand-телом → `watch` в другом терминале видит событие.
- `task package:deb` собирается, в пакете есть `/usr/bin/shoplannerctl`.

## Оставлено строителю

- Точное значение `servers` после конвертации так, чтобы restish строил `…/api/v1/<path>` и не дублировал
  `/api/v1` (проверить экспериментально с `OperationBase`/`servers`).
- Где restish хранит конфиг/кэш у встроенного CLI и как изолировать их от личного `restish` пользователя
  (`RSH_CONFIG_DIR` и т.п. по умолчанию — свой каталог `shoplannerctl`).
- Как `watch` получает токен: переиспользовать хендлер напрямую (собрать `AuthContext` самому) или читать
  `TokenStore` по тому же ключу — выбрать то, что не дублирует логику login/refresh.
- Как DELETE-операции с телом (`*-delete-members`, `*-delete-products`, `remove-favorite-products`) передаются
  restish — проверить, при необходимости отметить в документации.
- Кэшировать ли пароль — нет, по умолчанию только токены.

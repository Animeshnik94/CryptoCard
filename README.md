<div align="center">

# CryptoCard

**Hold USDC and USDT. Spend in EUR, USD or GBP.**
The conversion happens at a price you approved before the payment ran.

![Go](https://img.shields.io/badge/Go-1.23-00ADD8?logo=go&logoColor=white)
![Flutter](https://img.shields.io/badge/Flutter-3.47-02569B?logo=flutter&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-7-DC382D?logo=redis&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-compose-2496ED?logo=docker&logoColor=white)
![Tests](https://img.shields.io/badge/tests-83%20passing-00FF9D)

</div>

---

<div align="center">

| Balance | Card | Activity |
|:---:|:---:|:---:|
| <img src="docs/screenshots/02-home.png" width="240"> | <img src="docs/screenshots/03-card.png" width="240"> | <img src="docs/screenshots/04-activity.png" width="240"> |

| Deposit | Pay | Pre-Payment Preview |
|:---:|:---:|:---:|
| <img src="docs/screenshots/05-deposit.png" width="240"> | <img src="docs/screenshots/06-pay.png" width="240"> | <img src="docs/screenshots/09-preview.png" width="240"> |

| Sign in | Profile & security |
|:---:|:---:|
| <img src="docs/screenshots/01-welcome.png" width="240"> | <img src="docs/screenshots/07-profile.png" width="240"> |

</div>

---

## What it does

A crypto-backed debit card platform. A user holds stablecoins, is issued a
virtual card, and spends in fiat. Behind each payment:

1. **Smart routing** picks the wallet that costs the user least, comparing
   holdings in different assets on equal terms.
2. A **binding quote** is issued with an itemised fee breakdown and a 30-second
   life.
3. The **Pre-Payment Preview** shows exactly what will be charged.
4. Execution consumes the quote and charges *that* number — never a recomputed
   one.

Money movement is recorded as **double-entry bookkeeping**. Balances are never
written directly; they are the consequence of balanced ledger postings.

## Stack

| | |
|---|---|
| **Backend** | Go 1.23 · Fiber v2 · GORM · PostgreSQL 16 · Redis 7 |
| **Mobile** | Flutter 3.47 · Dart 3.13 · Riverpod · Dio |
| **Infra** | Docker Compose · golang-migrate |
| **Docs** | OpenAPI 3.1 — 30 paths, 33 schemas |

## Quick start

Requires [Go 1.23+](https://go.dev/dl/), [Docker](https://www.docker.com/products/docker-desktop/)
and [Flutter](https://docs.flutter.dev/get-started/install).

```bash
git clone https://github.com/Animeshnik94/CryptoCard.git
cd CryptoCard
```

**1. Create the environment file**

```bash
cp backend/.env.example backend/.env
```

Replace the three `CHANGE_ME` placeholders with real random values. The app
refuses to start outside development if they are left as they are.

```bash
openssl rand -base64 48
```

**2. Start the stack**

```bash
docker compose up -d --build
```

PostgreSQL, Redis, migrations and the API come up in that order — the API
cannot start against an unmigrated database.

```bash
curl http://localhost:8080/health
```

**3. Run the app**

```bash
cd mobile && flutter run -d chrome --dart-define=API_BASE_URL=http://localhost:8080
```

**Useful:**

```bash
docker compose logs -f api
```

```bash
docker compose down -v
```

`down -v` deletes the volumes, giving a clean database next time.

### Trying it end to end

There are no vendor accounts to set up. The card issuer, the crypto custodian
and the price feed all ship with working in-process sandboxes, so the whole
product runs offline:

1. Create an account in the app.
2. Fund it — `POST /v1/sandbox/deposits` credits USDC without touching a chain.
3. Issue a card, reveal its number, freeze it, set limits.
4. Pay a merchant and watch the ledger entries behind the transaction.

Card issuance needs KYC level 1; the sandbox has no verification flow, so raise
the tier directly:

```sql
UPDATE users SET kyc_level = 2, status = 'active', email_verified_at = NOW()
WHERE email = 'you@example.com';
```

### On a phone

The web build can be opened on a phone on the same network. Point the app at
the machine's LAN address — a phone resolving `localhost` reaches itself:

```bash
cd mobile && flutter run -d web-server --web-hostname 0.0.0.0 --web-port 8090 --dart-define=API_BASE_URL=http://192.168.1.10:8080
```

Add that origin to `CORS_ALLOWED_ORIGINS` in `backend/.env` and allow ports
8080 and 8090 through the firewall.

## Screens

**Home** — total balance in the display currency, holdings per asset, deposit /
send / pay, card preview, recent activity.
**Card** — the card face, one-time PAN reveal, freeze, Apple Pay, limits.
**Activity** — filters, grouped by day, incoming in the accent colour.
**Deposit** — asset and network picker, QR, address, an unmissable warning.
**Pay** — numeric keypad, quote, Pre-Payment Preview with a live countdown.
**Profile** — display currency, security log, sign out on one or all devices.

The tab bar has three destinations — hold, spend, review — because those are
what a user does daily. Profile is reached from the avatar; putting settings in
the bar would dilute all four.

## Architecture

Dependencies point inward. `domain` imports nothing internal; every other layer
depends on it, never the reverse.

```
cmd/api                 entrypoint, wiring, graceful shutdown
  └── transport/http    Fiber router, middleware, handlers, DTOs
        └── service     business logic — the only layer that decides what may happen
              └── repository   persistence contracts + PostgreSQL
                    └── domain entities, money arithmetic, errors
  platform/             crypto, JWT, logging, validation, DB and Redis clients
  provider/             vendor interfaces + working sandboxes
  worker/               background jobs
```

Four rules hold throughout:

- **`domain` has no outward dependencies.** It is testable without a database,
  an HTTP server or a vendor account.
- **Only `LedgerRepository.Post` writes a balance.** Everything else reads.
- **GORM errors never escape the repository layer.** They become domain errors,
  so no layer above knows which ORM is in use.
- **Domain structs are never serialised directly.** Every response is built by
  an explicit mapper, so adding a field to a domain type cannot silently
  publish it.

## Engineering decisions

<details>
<summary><b>Money is <code>NUMERIC(38,18)</code> and <code>shopspring/decimal</code> — never <code>float64</code></b></summary>

In binary floating point `0.1 + 0.2 != 0.3`. A test adds `0.000001` a million
times and asserts the result is exactly `1`. Amounts cross the API as strings
so a JSON number never passes through a `double` on the client either — through
a `double`, `105.42` becomes `105.41999999999999`.
</details>

<details>
<summary><b>The ledger is double-entry and append-only</b></summary>

Every movement writes balanced rows inside one transaction, and per asset the
debits must equal the credits. `UPDATE` and `DELETE` on `ledger_entries` and
`audit_logs` are blocked by a database trigger — verified by trying it.
Corrections are new reversing entries, so what the system believed at each point
in time survives.

After a full end-to-end run, reconciliation showed zero drift on every wallet,
every entry group netted to zero, and the system float exactly mirrored total
customer holdings.
</details>

<details>
<summary><b>Wallets are locked in sorted ID order</b></summary>

Not one `WHERE id IN (...)` query: PostgreSQL gives no ordering guarantee
there, and two transactions grabbing the same pair of wallets in opposite
orders deadlock. Sorted individual locks make them queue instead.
</details>

<details>
<summary><b>The quoted price is the charged price</b></summary>

`POST /v1/payments` reads the amount from the stored quote and never recomputes
it. Whatever the market did between the user seeing the number and pressing
pay, they are charged what they approved. If the market moved too far the quote
expires and they confirm a new one.
</details>

<details>
<summary><b>No PAN or CVV is ever stored</b></summary>

The `cards` table holds an opaque provider reference, the last four digits and
a token. Full details are fetched on demand and proxied straight through, which
keeps the database out of PCI scope. Every reveal is audited *before* the
response is sent — if that write fails, the reveal is refused rather than
served without a trace.
</details>

<details>
<summary><b>Login does not leak whether an account exists</b></summary>

An unknown email still runs a full Argon2 verification against a dummy hash, so
response time does not distinguish "no such user" from "wrong password".
Argon2id costs ~108 ms per hash — inside the OWASP band, expensive to brute
force, invisible to a real user.
</details>

<details>
<summary><b>A deposit credits exactly once</b></summary>

Three independent guards: a row lock, a status and confirmation check, and a
unique index on `(network, tx_hash, output_index)`. A duplicated webhook, a
retried worker and a chain reorganisation all fail closed.
</details>

<details>
<summary><b>Refresh tokens rotate, and reuse revokes the family</b></summary>

Presenting a token that was already rotated means it was captured. The
legitimate client and the attacker both hold tokens from that session and there
is no way to tell them apart, so the whole family is revoked. On the client,
concurrent 401s collapse onto a single refresh — ten parallel calls each firing
their own would revoke one another.
</details>

<details>
<summary><b>Rate limiting fails open</b></summary>

If Redis is down, requests are allowed rather than rejected. A cache outage
should not take authentication offline, and the per-account lockout still
applies.
</details>

## API

Base path `/v1`. Full specification: [`backend/docs/openapi.yaml`](backend/docs/openapi.yaml).

| | |
|---|---|
| **Auth** | register, login, refresh, logout |
| **Profile** | account, update, security log |
| **Wallets** | portfolio, single balance |
| **Cards** | issue, list, reveal, freeze, unfreeze, limits, Apple Pay, close |
| **Deposits** | address, list, history |
| **Payments** | preview, quote, execute |
| **Transactions** | history, detail, ledger entries, stats |
| **Webhooks** | custody notifications (HMAC-signed) |

Errors share one shape with a stable `code`; switch on the code, not the
message. `POST /v1/cards` and `POST /v1/payments` accept an `Idempotency-Key`
— a repeat replays the stored response, the same key with a different body is
rejected with `409`.

## Testing

```bash
cd backend && go test ./...
```

```bash
cd mobile && flutter test
```

75 backend tests, 8 client tests. Coverage is highest where mistakes are most
expensive: 95.7% on JWT, 94.0% on password and token crypto, 63.5% on the
domain.

The race detector needs cgo, which needs a C compiler — unavailable on a bare
Windows install but present in the container:

```bash
docker compose run --rm api go test -race ./...
```

## Deployment

The `Dockerfile` produces the deploy artefact: a multi-stage build emitting a
static binary in Alpine, running as a non-root user.

```bash
docker build -t cryptocard-api:latest ./backend
```

**Before going to production**, the configuration validator enforces most of
this and refuses to start otherwise:

- [ ] Real secrets — `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET` (different, 32+
      bytes each), `POSTGRES_PASSWORD`, `CUSTODY_WEBHOOK_SECRET`
- [ ] `POSTGRES_SSLMODE=require` or `verify-full`
- [ ] `LOG_FORMAT=json`
- [ ] `CORS_ALLOWED_ORIGINS` set to real origins, never `*`
- [ ] `CARD_PROVIDER` and `CUSTODY_PROVIDER` switched off `mock`
- [ ] TLS terminated in front of the API
- [ ] The application's database role denied `TRUNCATE` on the financial tables
      — the append-only triggers catch `UPDATE` and `DELETE`, which are
      row-level, but `TRUNCATE` is not

**Mobile.** Android builds from Windows or Linux. iOS needs macOS, or a cloud
runner such as Codemagic plus an Apple Developer account for TestFlight
distribution.

## Known limitations

Stated plainly rather than discovered later.

- **Apple Pay In-App Provisioning cannot work in the sandbox.** The response
  shape is right and the iOS integration can be built against it, but adding a
  card to a real Wallet needs an entitlement Apple grants only to card issuers.
- **Sign in with Apple and Google are not exposed.** Verifying a provider ID
  token properly needs that provider's JWKS, key rotation, and for Apple an
  ES256-signed client secret — none of it exercisable without paid developer
  accounts. Rather than ship endpoints that answer "not configured", the routes
  are absent. The service layer and `oauth_identities` table still model
  federated logins, so adding a verifier later touches the handler and router
  only.
- **On-chain withdrawals are not implemented.** The domain and quoting support
  them; there is no endpoint and no custodian integration, so the app says so
  instead of offering a button that leads nowhere.
- **Email verification and KYC are modelled but not implemented.**
  `users.status` and `kyc_level` are enforced everywhere they matter — an
  unverified account cannot be issued a card — but nothing moves an account
  through the tiers.
- **No integration tests against a live database.** The domain and platform
  layers are well covered; repositories and services are verified by
  compilation and by the end-to-end run, not by automated tests.
- **Fonts are not bundled.** The type scale names Inter and JetBrains Mono; with
  no bundled face, the platform default is used — SF Pro on iOS, which is close
  by design.

## Layout

```
CryptoCard/
├── backend/
│   ├── cmd/api/            entrypoint
│   ├── internal/
│   │   ├── config/         environment loading and validation
│   │   ├── domain/         entities, money, errors — no internal deps
│   │   ├── platform/       crypto, jwt, logger, validator, postgres, redis
│   │   ├── provider/       vendor interfaces + working sandboxes
│   │   ├── repository/     persistence contracts + PostgreSQL
│   │   ├── service/        business logic
│   │   ├── transport/http/ router, middleware, handlers, DTOs
│   │   └── worker/         background jobs
│   ├── migrations/         versioned SQL, applied by golang-migrate
│   ├── docs/openapi.yaml
│   └── Dockerfile
├── mobile/
│   └── lib/
│       ├── design/         tokens, theme, shared components
│       ├── data/           models, HTTP client, repository
│       ├── state/          Riverpod providers
│       └── features/       one folder per screen
├── docs/screenshots/
└── docker-compose.yml
```

Migrations are the single source of truth for the schema. `AutoMigrate` is
deliberately unused: letting an ORM reshape a financial schema at boot is how a
deploy silently drops a constraint.

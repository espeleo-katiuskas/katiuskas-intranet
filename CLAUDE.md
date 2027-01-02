# CLAUDE.md

Guidance for working in this repository. It is short on purpose: it holds what has to be at hand
in every session — conventions, commands and the invariants that are easy to break. The long
explanations live in `docs/`; read the one that matches the task before changing a resource.

## Language

- **All code** (identifiers, comments, logs, API error messages): **English**.
- **Documentation** (`docs/`): **English**, in every file. The `README.md` is still in Spanish for
  now. The Spanish words of the club's domain stay as they are when quoting what the interface
  shows.
- **Frontend** (`web/`): all user-visible text in **Spanish** — it's the interface for
  Club de Espeleología Katiuskas, a Spanish caving club. JS/HTML identifiers stay in English.

## Where to look

| File | What it has |
|---|---|
| `docs/api.md` | every endpoint: who can call it, parameters, errors, objects. `backend/openapi/openapi.yaml` is the contract |
| `docs/database.md` | tables, columns, constraints, triggers, seeded data, migrations |
| `docs/backend-internals.md` | the long form, resource by resource: users/auth/roles, activities, distributions, licenses, dues, leaves, library, places, archive, Telegram, accounting, test helpers |
| `docs/frontend.md` | the conventions every page shares and each page in detail |
| `docs/architecture.md` | overview and business rules |
| `docs/environments.md`, `docs/deployment.md` | local / testing / production, and how to deploy |
| `docs/roadmap.md` | what is planned and not done yet, with the questions to settle before building it |
| `docs/osm-integration.md` | how the places use OpenStreetMap: what is built, the decisions and why, what OSM has, what is open |

Keep them in sync in the same change as the code: a route, body or error → `openapi.yaml` and
`docs/api.md`; a migration → `docs/database.md`; a rule or invariant → its section in
`docs/backend-internals.md` (and `architecture.md` if it is mentioned there); a page →
`docs/frontend.md`. `docs/*.md` never mention this file.

## Commands

Local stack (Postgres + API + Caddy-served frontend); API on `:64711`, frontend on `:64710` with
`/api/*` proxied:
```sh
docker compose up --build
docker compose build api && docker compose up -d api     # after a backend change; the frontend needs no rebuild
```
Migrations and first admin (once per fresh database); there are no passwords, sign-in is a magic
link:
```sh
export DATABASE_URL=postgres://intranet:intranet@localhost:64712/intranet?sslmode=disable
make migrate-up      # goose, db/migrations/
make seed-admin      # idempotent; admin@club.test / 600000000 unless SEED_ADMIN_* overrides
```
With `SMTP_HOST` unset the API logs the link instead of emailing it (`docker compose logs api`), or
mint a session token directly with `scripts/get-token.sh <login>` — **dev only, never on testing or
production**.

Backend tests (from `backend/`); they run against a real Postgres, never mocked:
```sh
docker exec katiuskas-intranet-postgres-1 psql -U intranet -d postgres -c "CREATE DATABASE intranet_test;"
export TEST_DATABASE_URL=postgres://intranet:intranet@localhost:64712/intranet_test?sslmode=disable
go test ./...    # or ./internal/users/...   or  -run TestCreate
```
Without `TEST_DATABASE_URL` those tests `t.Skip`. The test database is only checked for existing at
all, never for which migrations it has: **after adding a migration drop and recreate it** (`DROP
DATABASE intranet_test`, then the `CREATE DATABASE` above) or tests fail with "column … does not
exist". CI starts fresh each run.

Other checks: `go build ./...`, `go vet ./...` (from `backend/`), `make run` (no Docker),
`make build`, and after editing the spec `pip install openapi-spec-validator==0.9.0` (once) and
`openapi-spec-validator backend/openapi/openapi.yaml`, which is what CI runs: a plain YAML parse
does not see a description with a comma outside quotes, which is split into keys of its own.
Before committing Go code (global rule): `go fmt`, `go build`, `go vet`, `go test -race`,
`staticcheck`, `govulncheck`, in that order.

Frontend (plain ES modules, no build step, so these are the only safety net), before a commit that
touches `web/`:
```sh
for f in web/js/*.js; do node --check "$f"; done
biome lint web/js
biome format web/js        # --write to apply it: two spaces, single quotes, 100 columns
```
To see a page, drive headless Chromium over the DevTools protocol with a small Python script
(details in `docs/frontend.md`); start it once in the background:
```sh
chromium --headless=new --disable-gpu --no-sandbox --user-data-dir=/tmp/chromium-profile --remote-debugging-port=9333 about:blank &
```
Sign in there with `localStorage.setItem('token', '<token from get-token.sh>')` before navigating.

Dropping files in (no rebuild or restart; both directories are gitignored): club documents into
`./archive/`, per-person files into `./user-files/<login>/`, a license copy into that person's
`licencias/` as `yyyy-mm-dd-tipo_de_licencia.ext` (thumbnails with
`scripts/generate-license-thumbnails.sh`; on the club's host a timer runs it every 15 minutes). See
`docs/backend-internals.md`.

### Environments (`docs/environments.md`)

Local Docker stack (where changes are tried first), **testing** (`testing.katiuskas.es`) and
**production** (`intranet.katiuskas.es`): the last two are systemd installations side by side on the
club's host (`/opt/katiuskas-intranet-testing` and `/opt/katiuskas-intranet-stable`, units
`katiuskas-intranet-testing.service` and `katiuskas-intranet-stable.service`; the deployment tool is
in `/opt/katiuskas-intranet-deploy`), each with its own database, directory and Telegram bot,
sharing `ARCHIVE_ROOT` and `USER_FILES_ROOT` (the directories the API writes to,
`ACTIVITY_RESOURCES_ROOT`, `TRANSACTION_FILES_ROOT`, `LIBRARY_FILES_ROOT` and `PLACE_FILES_ROOT`,
are separate in each, and testing gets production's files hard-linked). Production deploys without
Docker (`docs/deployment.md`).

- **The host pulls**: `scripts/deploy.sh` (run by one systemd unit, `deploy/systemd/`) asks GitHub
  what each environment should run — the tip of `main` for testing, the highest semver tag for
  production — and updates what differs. it is started within seconds of a push (the webhook
  receiver creates a file that a systemd path unit watches; a request that arrives while a
  deployment runs is queued, several merge into one rerun) and, as a safety net, by a timer every 15
  minutes; its output is in the unit's journal; **nothing in the request decides what is deployed**
  (the receiver only checks GitHub's signature). So merging into `main` is a live deploy, and
  migrations run against a copy of real data. `ci.yml` only checks the code (format, build, vet,
  staticcheck, tests with `-race`, vulnerabilities, the frontend, the spec and the image). Roll
  production back by tagging a new, higher version.
- Production is backed up every night (`scripts/backup.sh`, a timer; database and files, with a
  retention and an optional hook to copy them off the host: `docs/environments.md`, "Backups").
- Failures are told by Telegram: the API watches its own status (database, directories, disks:
  `adminstatus.Monitor`) and a failed deployment or backup runs `scripts/notify-failure.sh`
  (`docs/environments.md`, "Alerts when something fails").
- Testing's database is a copy of production's, refreshed every day by a timer
  (`scripts/copy-prod-to-testing.sh`, `katiuskas-intranet-copy-testing.timer`; it shares
  `deploy.sh`'s lock, so it never runs during a deployment): it holds real personal data and
  anything done there is overwritten.
- Because the archive and the per-person files are shared, don't grant admin/board in testing (it
  would open every member's personal documents). Memoria and transaction files can be uploaded and
  deleted there: testing has its own directories, hard-linked from production's at each copy.
- `web/` is served by Caddy with `Cache-Control: max-age=3600`, so a browser may keep an old script
  up to an hour after a deploy.

## Architecture essentials

Each point is the short version; the reasons and the edge cases are in `docs/backend-internals.md`.

**Layers.** `backend/internal/httpapi` (router, request logging, `WriteJSON`/`WriteError`) → one
package per resource (`users`, `roles`, `memberships`, `licenses`, `board`, `activities`,
`activityresources`, `distributions`, `material`, `tokens`, `accounting`, `budgets`,
`transactionfiles`, `library`, `places`, `areas`), each `model.go` / `repository.go` (pgx) /
`service.go` / `handler.go`; only `handler.go` knows HTTP. Each package registers its routes with
`RegisterRoutes(mux)`, wired in `cmd/api/main.go`. `internal/archive`, `internal/userfiles` serve a
read-only directory tree from disk (no repository; every caller path goes through `Service.resolve`)
and `adminstatus` only reads (the people and requests of its "Actividad" come from
`tokens.last_used_at` and from `request_counts`, which the `requestcount` middleware in `cmd/api`
fills; the same middleware fills `user_activity`, a row per person and day in the club's time zone,
which the calendar of `/admin` reads through `GET /admin/activity`). **The API shuts down in an
orderly way** on SIGTERM/SIGINT (`serve` in `cmd/api/main.go`): requests in flight finish, what runs
in the background is waited for if it was started with `httpapi.Go` (use it, not a bare `go`, for a
notification or email that must not be lost; never for work that sleeps until a deadline), and the
request counts are stored. Packages that can't import each other use small local interfaces
satisfied structurally (`UserLookup`, `DuesLookup`, `LicensesLookup`…).

**`db.PGX`.** Repositories take the subset of `*pgxpool.Pool` they call, so tests give them a
transaction (`testutil.NewTx`) that is rolled back. A `Begin` on top of a transaction is a
*savepoint*: deferred constraint triggers never fire there, which is why accounting forces `SET
CONSTRAINTS … IMMEDIATE` and puts it back.

**Auth.** One opaque, revocable, database-backed session token (hash stored; no JWT, no refresh
pair), roles resolved live on every request (`internal/tokens`). `Authenticator.Protect` *always*
also requires admin, board or member on top of the roles a route lists, so someone holding only
`material` or `money` is refused everywhere. The token is mirrored in the `katiuskas_session` cookie
only for `ProtectAllowingCookie`, used by the file-serving routes of archive and userfiles (and
nowhere else). Magic-link token 128 bits (it travels in a URL), 6-digit code bounded by
`code_attempts`; the request and code-consume routes share one `IPRateLimiter`; the request says
when email+phone match nobody (404 `unknown_details`) or a person with no role that gives access
(403 `no_access`), a deliberate choice; the code route does not. Impersonation is admin-only,
short-lived (`ImpersonationTokenTTL`) and `POST /auth/impersonate/exit` needs only `RequireAuth`.

**Roles.** `admin`, `board`, `member`, `former_member` are system roles; `board`, `member`,
`former_member` are automatic (computed live in `roles.Repository.ListNamesForUser` from
`board_members` and `memberships`, never granted by hand, 409). Revoking `admin` is refused from the
last admin (`last_admin`) and from oneself (`self_admin_removal`); deleting the last admin too.

**A person is only ever identified by `login`** (generated from the name, admin-editable). No
response or path carries the numeric user id; packages translate through their local `UserLookup`.
Listings that mix people `JOIN` against `users` instead of one lookup per row. `email` and `phone`
hold several values separated by a space; uniqueness across people is checked in Go
(case-insensitive email, digits-only phone), not by a constraint.

**Permission tiers.** `admin` everything. `board` reads everything and writes only activities,
holidays and material. `member` gets `MemberListing` (not `User`) from `GET /users` — never the
birth date, roles, DNI or contact — and may edit only its own contact fields (anything else is 403
`restricted_fields`). `GET /users` is unpaginated on purpose. Accounting writes: admin or `money`;
material movements: admin, board or `material`. **Whatever `material` can do, `board` can do too**:
a route or check that names `material` always names `board` with it.

**Activities.** Mandatory `leader_id`; only the organizer, admin and board edit or cancel; naming or
changing the organizer is admin/board only. **Only a `member` (a socio now) can be signed up to any
activity, of any type, federated or not (409 `not_a_member`)**; the participants list says who is
federated. In a `public` activity anybody can sign up anybody; in a `private` one only the
organizer, admin, board or somebody already signed up can. Each participant keeps who signed them up
and when (`added_by`, `added_at`). Memoria resources (`activityresources`): metadata in Postgres,
file bytes on disk keyed by the row id, created once with `O_EXCL` and **never rewritten** — other
directory trees share them by hard link, so a rewrite in place would corrupt both.

**Licenses, dues, leaves.** A license's type comes from the `license_types` catalog; `year` is the
year it covers, valid to 31 December (never stored); it may be assigned to anyone who was a socio at
some point of that year; an optional `transaction_id` (the payment, set and taken back by
`/licenses/{id}/payment`) must point at a transaction with an entry on an `allows_licenses` account.
A license is also *processed* and *delivered* (dates, `/licenses/{id}/progress`) and only a
processed one makes somebody federated. Licenses are sent to the federation in a batch (`POST
/licenses/process`, page `/tramitar`): all marked as processed and the payment written from an asset
account into the expense account marked `accounts.federation_fees`, in one database transaction.
A type the club processes (one with a price in some year; the API
says `can_process`) is entered paid, with the price of the type for that year
(`license_type_prices`, set for a calendar year and holding for the following ones until another is
set; an extension costs the difference of the two prices of its year, so the type extended into is
always dearer), frozen, and it is entered with its payment (a `transaction_id`, or an `account_id`
that records it in the accounting in the same database transaction) and only for somebody who has
the annual due of that year (`due_not_paid`) and who is not on temporary leave every day of it
(`on_leave`; such a person owes no due either); it is not processed before it is paid
(`license_not_paid`). Any other is recorded as processed on its date, with no price, payment or
delivery (`club_processed` in the API); a type may limit the age (year of the license minus year of
birth: adult 18+, Infantil 0–13, Juvenil 14–17). A person has one license per year of those the club
processes (`can_process`; any number of the others); another is an *extension* of it
(`extends_license_id`), allowed only along `license_type_extensions` (larger zone A < B < B1, larger
coverage BASICA < PLUS, same age band). A
due is one row per `(user, year)`, tied to its transaction (`allows_dues` account) and deleted with
it, except one of an age band that costs 0 (`due_fees`), which has none; the first due of a person
with no membership also opens the membership. A due and a license of the club for that year can be
paid in one transaction (`POST /users/{login}/dues-with-license`). A temporary leave hangs off the
person and must fall inside one of their membership periods (checked in Go). Periods never overlap
(an `EXCLUDE` constraint).

**Distributions** (the club hands things out; `draft → open → closed → done`, deliverable in any
state but `draft`). Units are rows per person (or per person and article with a `quantity`); `price`
is frozen when entered; an `all_members` distribution gives every member on `cutoff_date` an
automatic own unit (`SyncAutomaticUnits`). Payment and collection are per row and partial
(`paid_quantity`, `picked_up_quantity`); articles can have described numbers (`Serie: 124-133`), and
numbered items are paid and delivered one by one. Counting what is left of an article locks the
distribution row (`FOR UPDATE`). **Every payment is recorded in accounting**: the account paid in
(`account_id`, an `asset`) against the distribution's own income account or the one marked
`distribution_default`, one transaction per person, and deleting that transaction undoes the payment
(`UndoPaymentsOf`, via a hook wired in `cmd/api`).

**Accounting.** Double entry: a transaction has two or more entries that sum to zero, enforced by a
deferred constraint trigger (see `db.PGX` above). An account has child accounts **or** transactions,
never both (triggers, migration 00033). An account without a type inherits its parent's: rules use
`effective_type`, and `finishAccountChange` re-checks, in the same transaction, that distribution
accounts and the default stay `income`, and that `allows_dues`/`allows_licenses` accounts are
`income`. `GET /accounts` rolls balances and last movement up through the tree; the ledger of a
group lists its descendants with a combined running balance.

**Transaction files.** Tickets and invoices attached to a transaction (10 MiB each): metadata in
Postgres, bytes on disk in `TRANSACTION_FILES_ROOT` keyed by row id, created once and **never
rewritten** (like the memoria's; the prod→testing copy hard-links them, and `backup.sh` includes the
directory). Everybody sees `file_count`; admin, board and money read; admin and money attach and
remove; a transaction with files cannot be deleted. The type is decided from the bytes and only PDFs
and images are served inline.

**Material** (`internal/material`, page `/material`): one word for the club's material, everywhere.
A catalog entry is a *material item* with a *type* from the `material_types` catalog (its `kind` is
`rope` for Cuerda, `bag` for Saca and `general` for every other type), moved by *material
movements*. API under `/material/…` (`/material/items`, `/material/types`, `/material/movements`,
`/users/{login}/material/movements`), tables and types `material_*` (`material_items`,
`material_movements`, `material_item_quantities`, `material_item_type`…). A rope or a bag may have
an optional `color`, which is the last part of its name in the lists (so a search finds it). A
general type has *attributes* (text or enum, required or optional; values kept by id in
`material_items.attributes`) and says whether the description is required; no two items may be
exactly the same (`material_items_identity_key`), and the API builds the item's `display_name` from
its type, brand, model, attribute values and description (`docs/backend-internals.md`, "Material
types and attributes"). **A sale or a rental that costs something is recorded in accounting** in the
same database transaction: the asset account paid into (`account_id`, in the request) against the
income account marked `accounts.material_sale` / `material_rental`, and the movement keeps the
`transaction_id`; deleting that transaction is refused, deleting the movement deletes it. Don't
bring back `inventory`, `gear` or bare `item_`/`movement_` names for it.

**Budgets.** One per calendar year, income and expenses made of line items ("partidas"), each over
one or more leaf accounts of that type; both parts must add up to the same and every non-hidden
income/expense account must be in some item (checked in Go on `PUT /budgets/{year}`, which replaces
the whole budget). Anybody signed in reads (with the real amounts and the percentage); writes are
admin or `money`.

**Library** (`internal/library`, pages `/biblioteca` and `/ejemplar?id=`; not `internal/archive`,
which is the read-only tree of club documents, page `/archivo`). The club's books, magazines, maps,
topographies…: one `library_items` row is one copy, whatever it is, and has a type (`library_types`:
Libro, Revista, Mapa… edited by whoever manages the library). Anybody signed in (admin, board,
member) reads every datum and whether the item is available, **never who has it**, and adds
comments, files and photos; creating and editing items, and the cover, is admin, board or the
`biblioteca` role; seeing loans and recording lends and returns is those plus `material` (so `board`
always goes with it); deleting a loan is admin only. Only a current member can be lent an item; an
item has at most one open loan (partial unique index); no due date, only `lent_at` and
`returned_at`; an item has `acquired_on` and, optionally, `ended_on` with `end_reason` (lost,
withdrawn, sold): once it has left it is not available and cannot be lent, and while it is out it
cannot leave; an item that was ever lent cannot be deleted. Files and covers live in
`LIBRARY_FILES_ROOT` (default `library-files` next to `ACTIVITY_RESOURCES_ROOT`), keyed by row id,
created once and **never rewritten**, like the other file trees.

**Places** (`internal/places`, pages `/lugares` and `/lugar?id=`). The catalogue of caves, shafts,
canyons, via ferratas, huts…: a type from `place_types`, whose **kind** (`cave`, `canyon`,
`general`) decides what a place has — a subtype (cueva, sima…: the catalogue `place_subtypes`,
required), a depth, a horizontal length and a geology (what it is formed in: `place_geologies`,
optional; both catalogues an admin edits) only for a cavity, a technical sheet for a cavity or a
canyon — and which is fixed for Cavidad and Cañón (an admin adds the general types). A type says
whether its places have a **state** (`has_state`: Cavidad, Cañón and Vía ferrata do, and a place of
any other has none), and the other names of a place are an array (`alt_names`). A **system**
(`place_systems`, `/systems`, pages `/sistemas` and `/sistema?id=`) groups cavities that are
connected underground: a name, a description and files of its own; a cavity is in at most one
(`places.system_id`, caves only), any member sets them, and the page of a cavity in a system shows
the description and the files of the system. A place has **one main coordinate in the `places` row**
(WGS84 `lat`/`lon`, so there is always one, with no trigger), and an optional altitude in metres
above sea level, a zone that says where it is and any number of `place_points` (parking, approach,
waypoint, access, other). **Zones** (`internal/areas`, `/areas`) are a tree of any depth with no
levels in the code (`kind` is the text that names each one): the 195 states of the UN and, for
Spain, its communities, provinces and municipalities are seeded (migration 00062, generated by
`scripts/generate-areas-seed.py`; Ceuta and Melilla, autonomous cities, have neither province nor
municipality: migration 00074), and so are the 51 territories of ISO 3166-1 that are not states
(Gibraltar, Greenland…), below the state that administers them (migration 00077), and Antarctica,
Western Sahara and Taiwan, as roots of kind "Territorio" (migration 00078); a place points at
the most specific zone it is in (`area_id`, at least the country) and the rest are its ancestors.
Any member adds a zone that is missing, except in Spain (seeded: only admin adds there); only admin
adds a country and renames, moves, merges and deletes them. Names are unique below a zone ignoring
case, accents and punctuation (`norm_name`, `areas.Normalize`). Any member reads, creates and
changes places and their points, and the API says who and when (`created_by`, `updated_by`,
`updated_at`); only admin and board delete a place; only admin manages the types. Any member
attaches photos and documents to a place (`place_files`, bytes in `PLACE_FILES_ROOT`, created once
and **never rewritten**, like the library's); whoever attached one, admin and board remove it. The
frontend reads UTM as well as decimals (`js/coordinates.js`) but the API only has latitude and
longitude. No PostGIS. The list has a map of the same places and each place a small one
(`js/map-common.js`: Leaflet and its clustering are copied into `web/vendor/`, tiles from the IGN,
Esri or OpenStreetMap). A local **mirror of OpenStreetMap** (`osm_elements`, `internal/osmmirror`,
loaded weekly by `cmd/osmsync` from Geofabrik's extracts with `osmium`: caves, canyons, mines, huts,
via ferratas) is kept apart from the places and joined by element type and id
(`places.osm_type`/`osm_id`); the API only reads it (`GET /osm/elements`, shown as grey rings on the
map of the list, from which a member makes a place that keeps the element), and nothing in the
intranet asks OpenStreetMap anything (`docs/osm-integration.md`). An activity goes to places of the
catalogue (`activity_places`, set by whoever can edit the activity; a place with activities is not
deleted). Not there yet: see `docs/roadmap.md`.

**Telegram** (`internal/telegram`, `internal/telegrambot`): plain `net/http` client, no SDK.
Notifications are fire-and-forget (own goroutine, bounded timeout, detached context), with two
exceptions: the startup message and the bot-flow magic-link DM. Every resource package takes an
`httpapi.MutationNotifier` and sends one message per meaningful change (`httpapi.NotifyAsync`,
`DiffFields` over a named field list that matches that endpoint's `UpdateInput`). The bot
long-polls; a linked chat does **not** log in on any message — it must prove the registered email,
and a shared contact is checked to be the sender's own (`isOwnContact`), both security rules.

**Testing helpers.** `internal/testutil`: `NewTx`, `InsertUser`/`InsertActivity`,
`InsertTransaction*`, `RoleID`/`LicenseTypeID`/`MaterialTypeID`, `UniqueEmail`, and
`FakeResolver` + `NewTestAuthenticator`/ `TokenFor` to mint bearer tokens for any role without the
real `tokens` table.

## Frontend essentials (`web/`)

Plain multi-page site, no SPA and no build step, on purpose: every page revalidates its session and
reloads its data. One `<page>.html` + `js/<page>.js` per view.
Every file name in `web/` is kebab-case, scripts included (`js/library-item.js`, never
`libraryItem.js`).

- Every authenticated page calls `await initPage({ requireAnyRole })` (`js/layout.js`): it validates
  the session (`GET /auth/me`), renders sidebar and topbar, applies `data-roles="admin,board"`
  visibility (UI only — the API is the authority) and returns the user. `login.html` is the only
  page without it. Permissions that depend on data loaded later are computed in JS and toggle
  `.hidden`.
- Every create/edit form is a `<dialog class="panel modal">` set up with `initModal(dialog, form?)`
  and opened with `openModal(dialog)` (`js/modal.js`, which keeps the page's scroll position).
- Errors: `showError(message)` opens a modal over everything that has to be closed, and
  `showFeedback` is the sticky success banner. There is no `#error` element. What a user sees must
  be Spanish: the API's messages are English, so `apiFetch` swaps them for the Spanish text of the
  error `code` in `js/error-texts.js` — **a new error code needs its entry there** (CI runs
  `scripts/check-error-texts.py` and fails otherwise).
- Testing and a local stack are marked in the topbar (badge, red band, `[Pruebas]` in the title) and
  on the login page, from the host name alone (`js/environment.js`); production shows nothing.
- `js/api.js` keeps the token in `localStorage` (`token`), `apiFetch` puts the API's error `code` on
  the thrown `Error`, and the page's independent requests go out together, drawing waiting on a
  `ready` promise only where needed.
- Dates and amounts of a table stay on one line (`.nowrap`, `.balance-cell`); money is
  `formatCurrency`, dates `formatDate`.
- Search boxes normalize accents and case (`normalizeForSearch` in `api.js`).
- **Some pages work with no connection** (a cave has none): the service worker `web/sw.js` serves
  copies when the network does not answer (`docs/frontend.md`, "Working without a connection"). A
  page that has to work off line goes in its `SEED_PAGES`, what it asks of the API goes in its
  `dataKind` (only GETs of places, their catalogues and systems are kept, never people or files),
  and the page must do without the rest. Nothing is written from the worker; what a person does
  with no connection waits in the outbox (`js/outbox.js`, IndexedDB, per login) and is sent when the
  connection is back (so far: memoria entries, edits of a place — sent as a `PATCH` of only the
  changed fields —, and new points, files and places; a new place gets its zone when it is sent).
- All user-visible text in Spanish; identifiers in English.
- **After any significant change to the frontend, check that it looks right on a desktop and on a
  phone.** Drive headless Chromium (see Commands) at about 1280 px wide and at about 390 px
  (`Emulation.setDeviceMetricsOverride` with `mobile=True`), and look at the page: nothing runs past
  the edge or makes the page scroll sideways (compare `documentElement.scrollWidth` with
  `clientWidth`), buttons and values are visible and not squeezed, and a table's last columns are
  not hidden (`stack-on-phone` turns a table into cards on a phone; `docs/frontend.md`, "Tables on a
  phone"). Dialogs too. Chromium caches `web/` for an hour: disable its cache
  (`Network.setCacheDisabled`) or the old script is what is tested.
- Per-page details (distributions, accounting, members, license thumbnails, admin…) are in
  `docs/frontend.md`.

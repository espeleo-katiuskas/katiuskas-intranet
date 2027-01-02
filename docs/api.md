# HTTP API

Quick reference for the endpoints of the club API. The complete contract, with every field
and every error, is in [`backend/openapi/openapi.yaml`](../backend/openapi/openapi.yaml); this
file is the summary for whoever only wants to know what exists and how to call it. How the
data is stored is in [`database.md`](database.md) and the business rules are in
[`architecture.md`](architecture.md).

Contents:

- [Conventions](#conventions)
- [System and session](#system-and-session)
- [People](#people)
- [Roles](#roles)
- [Sessions and impersonation](#sessions-and-impersonation)
- [Members](#members)
- [Activities](#activities)
- [Activity memoria](#activity-memoria)
- [Material](#material)
- [Library](#library)
- [Places](#places)
- [Public places](#public-places)
- [Zones](#zones)
- [Distributions](#distributions)
- [Document archive and per-person files](#document-archive-and-per-person-files)
- [Accounting](#accounting)
- [Budgets](#budgets)
- [Objects](#objects)

## Conventions

- **Base**: all routes hang from `/api/v1`. Bodies and responses are JSON, except
  files (`/archive/file/…`, `/users/{login}/files/file/…`, the file of a memoria resource), which
  are the raw bytes, and the creation of a memoria resource, which is `multipart/form-data`.
- **Session**: there are no passwords. `POST /auth/magic-link` sends a link with a code; it is
  exchanged for an opaque token with `POST /auth/magic-link/consume` (or `…/consume-code`) and that
  token goes in every request: `Authorization: Bearer <token>`. The token expires 30 days after its
  last use (every use renews it) and can be revoked. The file routes (`/archive/file/…`,
  `/users/{login}/files/file/…`) also accept the `katiuskas_session` cookie, which the API sets on
  sign-in, so that a document can be an ordinary browser link.
- **Baseline role**: almost every route with a session also requires being `admin`, `board` or
  `member` (a member with an active joining). Someone who only has another role, such as `material`
  or `money`, gets 403 everywhere. In the lists below, "Any baseline role" means exactly that.
  "The person themselves" is the person who owns the resource, identified by the `login` in the
  route.
- **People**: always named by `login` (for example `maria.garcia`), never by a numeric id. The
  other resources (activity, license, token…) do have a numeric id.
- **Dates**: a "date" field is sent as `YYYY-MM-DD`, but the response returns it as an RFC 3339
  timestamp at midnight UTC (`2024-03-15T00:00:00Z`): read only its first ten characters. A
  "datetime" field is a real timestamp.
- **Errors**: `{"error": {"code": "…", "message": "…"}}`, with the matching HTTP code. A
  malformed JSON is always `400 invalid_body` and an unexpected failure `500 internal_error`; they
  are not repeated on each route. The codes below come from the OpenAPI and were extracted from it
  automatically.
- **Methods**: each one means the same in every route.
  - `GET` reads. It changes nothing (apart from the session's usual renewal on use), it has no
    body and repeating it gives the same answer.
  - `POST` creates a new resource in a collection (`201`), or runs an action that none of the
    others describes (a sign-in, a payment, a delivery, a reversal…; `200` or `204`). Repeating it
    does it again.
  - `PUT` replaces the whole resource, or a whole ordered list, at a URL that is already known: what
    is not sent is not kept. Repeating it leaves the same result.
  - `PATCH` changes only the fields that are sent; what is left out stays as it was.
  - `DELETE` removes the resource at the URL, or undoes something (`204`, no body). Whatever
    selects what to undo goes in the URL or the query string. A resource that is in use is
    refused with `409` instead of being removed with what depends on it.
- **`PUT` of a record**: the resources that are edited as a whole form (a period, a license, an
  account, a transaction, an item of the material, a distribution…) are replaced with `PUT`: what is
  not sent is emptied or turned off. The few parts that a `PUT` leaves as they are when not sent are
  said in the route's description.
- **Paging**: the listings that grow without limit accept `limit` and `offset`. An out-of-range
  value goes back to the default (50 almost always) instead of giving an error.
- **Notation**: in bodies, a `*` marks the required field.

## System and session

No passwords: people sign in with a single-use link (or its 6-digit code) that arrives by email and,
if the person has linked Telegram, by Telegram too.

- **GET** `/health` — *Public*. Checks that the process is alive and reaches PostgreSQL. 200 or 503.
  - returns: 200 `JSON`
- **POST** `/auth/magic-link` — *Public*. Asks for a sign-in link with the person's email and phone.
  If the pair matches nobody it says so (`unknown_details`), so that whoever mistyped knows to check
  it; if it matches a person with no role that gives access, it says that (`no_access`), so that
  they know to ask the board. Limited by origin address.
  - body: `email*`, `phone*`
  - returns: 200 `JSON`
  - errors: 400 `invalid_body`, `missing_fields`; 403 `no_access`; 404 `unknown_details`; 429
    `rate_limited`
- **POST** `/auth/magic-link/consume` — *Public*. Exchanges the link's token for a session token.
  - body: `token*`
  - The session expires 3 hours after its last use instead of 30 days when the request is made
    through an address whose first label is `local` (`local.intranet.katiuskas.es`: the club's
    shared tablet)
  - returns: 200 `JSON`
  - errors: 400 `invalid_body`; 401 `invalid_token`
- **POST** `/auth/magic-link/consume-code` — *Public*. Exchanges the 6-digit code (plus email and
  phone) for a session token. Same limit by origin.
  - body: `email*`, `phone*`, `code*`
  - Same session lifetime rule as above
  - returns: 200 `JSON`
  - errors: 400 `invalid_body`, `missing_fields`; 401 `invalid_code`; 429 `rate_limited`
- **POST** `/auth/logout` — *Public*. Revokes the session token (knowing the token is the proof).
  Always answers 204.
  - body: `token*`
  - returns: 204
  - errors: 400 `invalid_body`
- **GET** `/auth/telegram-bot` — *Public*. Public username of the Telegram bot, to offer it as a
  second way to sign in. Empty if not configured.
  - returns: 200 `JSON`
- **GET** `/auth/me` — *Any baseline role*. Who owns the token and which roles they have now.
  Carries `impersonated_by` and `impersonation_seconds_left` (how long the impersonation has left,
  as a duration) in an impersonation session, and `real_roles` and `role_override_seconds_left`
  while an admin acts with other roles (`roles` are then the ones in force). It also renews the
  session cookie for as long as the session has left (the frontend calls it on every page load).
  - returns: 200 `JSON`
- **POST** `/auth/impersonate/exit` — *Any valid session*. Ends an impersonation and returns a new
  token for the admin who started it. (The frontend only uses it when it no longer has the admin's
  own session to go back to.)
  - returns: 200 `JSON`
  - errors: 409 `not_impersonating`
- **PUT** `/auth/role-override` — *A real admin's own session* (not an impersonation; only
  authentication is checked by the route, so it also works while acting with roles that are not
  admin). Makes the session act, for one hour (`config.ImpersonationTokenTTL`), with the given roles
  instead of the person's own, to see what somebody with those roles sees. Nobody's real roles
  change. Calling it again replaces the roles.
  - body: `roles*` (names of existing roles; at least one of `admin`, `board`, `member`)
  - returns: 200 `{roles, seconds_left}`
  - errors: 400 `invalid_body`, `invalid_roles` (empty), `unknown_role`, `no_baseline_role`;
    403 `forbidden` (not a real admin); 409 `impersonating`
- **DELETE** `/auth/role-override` — *A real admin's own session*. Puts the session back to the
  person's own roles; 204 also when there was no change to undo.
  - errors: 403 `forbidden`; 409 `impersonating`
- **GET** `/admin/status` — *Admin*. Version, database and migration, email, Telegram, timeouts,
  directories and how full their disks are, the state of the OpenStreetMap mirror and of its loads,
  what is wrong right now, and how much the API is used (people and requests in the last hour, day
  and month), of the running process. Never includes secrets.
  - returns: 200 `AdminStatus`
- **GET** `/admin/activity` — *Admin*. Who used the API each day: the days that have any activity,
  oldest first, with the people (by login) and the requests each made. `?days=` is how many days
  back to look, today included (365 by default, from 1 to 730). The days are the club's
  (Europe/Madrid). The requests of an administrator acting as somebody else do not count for that
  person; a request nobody signed in for counts for nobody. It only has what was recorded since this
  was put in place.
  - returns: 200 `AdminActivity`
  - errors: 400 `invalid_days`

## Club information

The "datos de interés" of the home page, as labelled values in the database. Readable by anybody who
can sign in; only admin changes them.

- **GET** `/club-info` — *Any baseline role*. The items, in their order.
  - returns: 200 `[ClubInfoItem]`
- **POST** `/club-info` — *Admin*. Adds an item, at the end.
  - body: `label*`, `value*`, `copy_value`, `copy_label`
  - returns: 201 `ClubInfoItem`
  - errors: 400 `invalid_label`, `invalid_value`, `invalid_copy`
- **PUT** `/club-info/{id}` — *Admin*. Replaces the item's fields (a `copy_value` or `copy_label`
  left out turns the button off); it keeps its place.
  - body: the same as creating
  - returns: 200 `ClubInfoItem`
  - errors: 400 as above; 404 `not_found`
- **DELETE** `/club-info/{id}` — *Admin*.
  - returns: 204; errors: 404 `not_found`
- **PUT** `/club-info/order` — *Admin*. Puts the items in the order of the ids given, which have to
  be all of them, each once.
  - body: `item_ids*`
  - returns: 200 `[ClubInfoItem]`
  - errors: 409 `reorder_mismatch`

## People

A person is always identified by their `login`, never by a numeric id.

- **GET** `/users` — *Any baseline role*. List of people. Admin and board get the full record
  (`User`); a member gets `MemberListing`, only of those who are or have been members.
  - returns: 200 `[User or MemberListing]`
- **POST** `/users` — *Admin*. Creates a person. The `login` is generated automatically and comes in
  the response.
  - body: `login`, `first_name*`, `last_name*`, `email`, `national_id`, `birth_date*`, `gender`,
    `phone`, `address`, `postal_code`, `city`, `province`, `emergency_contact`, `role_names`
  - returns: 201 `User`
  - errors: 400 `invalid_body`, `invalid_date`, `unknown_role`, `role_names`, `automatic_role`,
    `former_member`; 409 `duplicate`
- **GET** `/users/directory` — *Any baseline role*. Only `login`, first name and last name of
  everyone, and whether they are a `member` now or a `former_member`, to pick someone in a selector
  (an activity is only for members, a loan or a rental too, a sale is for members and former
  members).
  - returns: 200 `[DirectoryEntry]`
- **GET** `/users/{login}` — *The person themselves, admin or board*. Full record of a person.
  - returns: 200 `User`
- **PATCH** `/users/{login}` — *Admin; the person themselves only their contact details*. Modifies
  personal data. A member who touches other fields gets 403 `restricted_fields`.
  - body: `login`, `first_name`, `last_name`, `email`, `national_id`, `birth_date`, `gender`,
    `phone`, `address`, `postal_code`, `city`, `province`, `emergency_contact`
  - returns: 200 `User`
  - errors: 400 `invalid_body`, `invalid_date`, `invalid_login`; 403 `forbidden`,
    `restricted_fields`; 409 `duplicate`
- **DELETE** `/users/{login}` — *Admin*. Deletes the person (and their sessions and sign-in links),
  but nothing else: if they still have a role, a membership, a leave, a license, a board position,
  activities, dues, material movements or orders, it is refused until those are removed. The last
  admin cannot be deleted.
  - returns: 204
  - errors: 409 `cannot_delete_self`, `has_references`, `last_admin`

## Roles

`member`, `former_member` and `board` are automatic: they are computed from joinings and board
positions and are not assigned by hand.

- **GET** `/roles` — *Any baseline role*. Catalog of roles (name and description), not who holds
  them.
  - returns: 200 `[Role]`
- **POST** `/roles` — *Admin*. Creates a role.
  - body: `name*`, `description`
  - returns: 201 `Role`
  - errors: 400 `invalid_body`, `invalid_name`; 409 `duplicate`
- **DELETE** `/roles/{id}` — *Admin*. Deletes a role (system roles cannot be deleted, nor can one
  somebody still holds).
  - returns: 204
  - errors: 400 `invalid_id`; 409 `system_role`, `former_member`, `role_in_use`
- **POST** `/users/{login}/roles` — *Admin*. Gives a role to a person. Rejects the automatic ones.
  - body: `role_id*`
  - returns: 204
  - errors: 400 `invalid_body`; 404 `not_found`; 409 `automatic_role`
- **DELETE** `/users/{login}/roles/{roleID}` — *Admin*. Removes a role. An admin cannot remove their
  own (`self_admin_removal`) and the club cannot be left without an admin (`last_admin`).
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `self_admin_removal`, `last_admin`,
    `automatic_role`

## Sessions and impersonation

- **GET** `/tokens` — *Admin*. Everyone's sessions: the active ones by default; `status=all` adds
  the history. Marks the caller's own as `current`. `sort` (`last_used`, the default, `created`,
  `expires` or `person`, by name as it is read, then login) and `order` (`asc` or `desc`; the most
  recent first for the dates, A first for `person`) say in what order, which holds across pages:
  ties break by id, so paging neither repeats nor skips. A session never used counts as the oldest
  use.
  - query: `status`, `sort`, `order`, `limit`, `offset`
  - returns: 200 `[Token]`
  - errors: 400 `invalid_status`, `invalid_sort`, `invalid_order`
- **GET** `/users/{login}/tokens` — *That person, or admin*. The sessions a person has had, newest
  first, without the token value, with the one making the request marked `current`: all of them by
  default (the audit view), or only the ones not expired or revoked with `?status=active` (what a
  person sees of their own). Anybody else gets 403, also for a login nobody has, so it cannot be
  used to check which exist (admin gets 404). A session started by impersonating the person does see
  theirs, as the person would in their profile.
  - returns: 200 `[Token]`
  - errors: 400 `invalid_status`; 403 `forbidden`; 404 `not_found` (admin)
- **PATCH** `/users/{login}/tokens/{tokenID}` — *That person, or admin*. Changes a session: revokes
  it (`revoked: true`) and/or sets when it expires (`expires_at`, admin only). A session is never
  deleted: a revoked one stays on file and cannot be brought back.
  - Revoking ends it: the next request with it gets 401. A person closes their own sessions this
    way, the one in use included (that is signing out); not another's, and not through a session
    started by impersonating them (403): it can see the person's sessions but not end them, the
    admin leaves the impersonation first.
  - Since a session expires after its last use, setting `expires_at` also sets how long it lasts
    from now on (from now to that moment), so a later use does not undo it; a moment in the past
    ends it.
  - body: `revoked` (only `true`), `expires_at`; one of them at least
  - returns: 204
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_id`; 403 `forbidden`; 404 `not_found`
- **POST** `/users/{login}/impersonate` — *Admin*. Opens a short session (1 hour) that acts as that
  person. From inside an impersonation it is recorded as started by the original admin (the one
  behind it), not by the person they were acting as.
  - returns: 201 `JSON`
  - errors: 409 `cannot_impersonate_self` (oneself, the person the session already is, or the admin
    behind it), `not_eligible`

## Members

Joinings and leavings, annual dues, federative licenses, temporary leaves and the board (Junta
Directiva).

- **GET** `/users/{login}/memberships` — *The person themselves, admin or board*. Joining and
  leaving periods of a person.
  - returns: 200 `[Membership]`
- **POST** `/users/{login}/memberships` — *Admin*. Opens a membership period. Assigns the membership
  number the first time.
  - body: `start_date*`
  - returns: 201 `Membership`
  - errors: 400 `invalid_body`, `invalid_date`; 409 `overlapping_period`
- **GET** `/memberships` — *Admin or board*. Who is a member today.
  - returns: 200 `[Membership]`
- **PUT** `/memberships/{id}` — *Admin*. Corrects the dates of a period or closes it.
  - body: `start_date*`, `end_date`, `end_reason`
  - returns: 200 `Membership`
  - errors: 400 `invalid_id`, `invalid_date`; 409 `overlapping_period`, `outside_membership_period`
- **DELETE** `/memberships/{id}` — *Admin*. Deletes a period.
  - returns: 204
- **GET** `/users/{login}/dues` — *The person themselves, admin or board*. Registered annual dues,
  with the payment date.
  - returns: 200 `[Due]`
- **POST** `/users/{login}/dues` — *Admin*. Registers an annual due tied to the transaction that
  collected it, in either of two ways: with `transaction_id`, one already in the accounting, or
  with `account_id` (the asset account the money went into) and `amount`, which makes the API
  record the transaction too — the amount goes into that account and out of the income account
  that accepts dues (`income_account_id` says which when several do), on `occurred_on` (today by
  default), all or nothing. Exactly one of the two. If the person had no joining at all, it also
  opens one, starting on `start_date` (the day of the payment, with `account_id`).
  - body: `year*`, `transaction_id`, or `account_id`, `amount`, `income_account_id`,
    `occurred_on`; `start_date`. Without `amount` the due costs what the age band says (the age
    the person turns that year; see `/due-fees`); if that is 0, or `amount` is 0, nothing is paid:
    the due is recorded with no transaction and no `account_id` is needed
  - returns: 201 `Due`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_date`, `start_date_required`,
    `unknown_transaction`, `invalid_amount`, `account_required`, `unknown_account`,
    `account_not_asset`; 409 `due_already_recorded`, `transaction_not_for_dues`,
    `no_fee_for_age`, `no_dues_account`, `income_account_required`, `not_a_dues_account`,
    `account_has_children`
- **POST** `/dues-and-licenses` — *Admin*. Records at once the dues and licenses of several people
  paid together: one transaction into the `asset` account, all or nothing.
  - body: `account_id`, `occurred_on`, `description`, `people` (`login`, `year`, and `due`,
    `license_type_id` with `extends_license_id`, or `license_id`), `lines` (`account_id`,
    `amount`: anything else in the same transaction), `dues_income_account_id`,
    `license_income_account_id`, `occurred_at`, and `transaction_id` to edit that transaction:
    `lines` then replace its entries and the people are added to it
  - returns: 201 `{transaction_id}` (null if nothing costs anything)
  - errors: those of recording a due or a license, whose message starts with the person's `login`;
    400 `invalid_amount`
- **POST** `/users/{login}/dues-with-license` — *Admin*. Registers an annual due and a license of
  the club for the same year paid together, in one transaction: the whole amount into the asset
  account and out of the accounts that accept dues and licenses (one entry if it is the same one).
  With a due of 0 the transaction is the license's alone. The rules of `POST …/dues` and of
  `POST …/licenses` apply, and nothing is recorded if either is refused.
  - body: `year*`, `license_type_id*`, `account_id*`, `amount`, `income_account_id`,
    `license_income_account_id`, `occurred_on`, `start_date`
  - returns: 201 `{due, license}`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_date` and those of both routes; 409 idem
- **GET** `/due-fees` — *Admin or board*. The bands of the annual due: what it costs by age.
  - returns: 200 `[DueFee]`
- **POST** `/due-fees` — *Admin*. Adds a band.
  - body: `min_age*`, `max_age` (empty: and over), `amount*`
  - returns: 201 `DueFee`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_age_range`, `invalid_fee`;
    409 `overlapping_ages`
- **PUT** `/due-fees/{id}` — *Admin*. Replaces a band.
  - body: `min_age*`, `max_age`, `amount*`
  - returns: 200 `DueFee`
  - errors: as `POST`; 400 `invalid_id`; 404 `not_found`
- **DELETE** `/due-fees/{id}` — *Admin*. Deletes a band.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/users/{login}/due-fee` — *Admin or board*. What the person owes for the due of a year:
  their age that year and the amount of the band that covers it (`null` if none does).
  - query: `year` (default: this one)
  - returns: 200 `PersonDueFee`
  - errors: 400 `invalid_year`; 404 `not_found`
- **GET** `/dues` — *Admin or board*. The dues paid for a year and who still owes it: the people who
  are a member on the last day of the year (today, if it has not come yet) and have no due for it,
  except those on temporary leave every day of the year, who owe nothing (`on_leave` lists them).
  Also who was a member at some moment of the year (`members`, by name) and the years that have
  dues, newest first.
  - query: `year` (default: this one)
  - returns: 200 `YearDues`
  - errors: 400 `invalid_year`
- **DELETE** `/dues/{id}` — *Admin*. Deletes a due. Only the due: the transaction that paid it stays
  in the accounting, and so does the joining period that recording it may have opened.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/users/{login}/licenses` — *The person themselves, admin or board*. Federative licenses
  of a person.
  - returns: 200 `[License]`
- **POST** `/users/{login}/licenses` — *Admin*. Assigns a license. Only to someone who was a member
  at some point of its year.
  A person has one license per year of those the club processes (`can_process`); another one has to
  be an extension of it. The others are not limited. A license of a type the club processes is
  entered **paid**, at the price of the type for its year, and only for somebody who has paid the
  annual due of that year (`due_not_paid`): the body gives either `transaction_id` (a payment
  already in the accounting) or `account_id` (the asset account the money goes into; with
  `income_account_id` if several accept licenses, and `occurred_on`, today by default), which
  records the payment in the accounting in the same database transaction. It is neither processed
  nor delivered until `PUT /licenses/{id}/progress` says so. A license of any other type is
  recorded as processed (obtained) on its date, with no price, no payment and no delivery
  (`delivered_on` is refused: `license_not_deliverable`). The type may limit the age (the year
  of the license minus the year of birth). See "Licenses" in `architecture.md`. The date of a
  license is `processed_on`: for any other type, the day it was obtained (today if left out).
  - body: `license_type_id*`, `other_detail`, `year*`, `transaction_id`,
    `account_id`, `income_account_id`, `occurred_on`, `extends_license_id`, `price`,
    `processed_on`, `delivered_on`
  - returns: 201 `License`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_date`, `invalid_license_type`,
    `invalid_other_detail`, `unknown_transaction`, `invalid_extension`, `invalid_price`,
    `price_not_allowed`, `payment_required`, `unknown_account`, `account_not_asset`;
    409 `due_not_paid`, `on_leave` (a license of the club for somebody on temporary leave every day
    of its year), `nothing_to_pay`, `no_license_account`, `income_account_required`,
    `account_has_children`, `not_active_member`, `transaction_not_for_licenses`,
    `license_in_year`, `extended_not_processed`, `already_extended`, `not_an_extension`,
    `delivered_not_processed`, `license_not_deliverable`, `no_price_for_year`, `age_out_of_range`
- **PUT** `/licenses/{id}` — *Admin*. Corrects a license.
  - body: `license_type_id*`, `other_detail`, `year*` (the dates are set with `/progress`)
  - returns: 200 `License`
  - errors: 400 `invalid_id`, `invalid_body`, `missing_fields`, `invalid_date`,
    `invalid_license_type`, `invalid_other_detail`
- **DELETE** `/licenses/{id}` — *Admin*. Deletes a license.
  - returns: 204
  - errors: 409 `license_has_extension`
- **GET** `/licenses` — *Admin or board*. The licenses of everybody, newest year first and by
  name. `?year=` narrows to one year; `?pending=payment|processing|delivery` keeps what still
  needs that step.
  - returns: 200 `[License]`
  - errors: 400 `invalid_year`, `invalid_pending`
- **PUT** `/licenses/{id}/progress` — *Admin*. Records when it was processed and delivered
  (null = not yet; both are replaced). A license with a price is not processed before it is paid.
  - body: `processed_on`, `delivered_on`
  - returns: 200 `License`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_date`; 404 `not_found`;
    409 `delivered_not_processed`, `license_not_paid`, `license_not_deliverable`
- **POST** `/licenses/process` — *Admin*. Marks several licenses as processed and records what the
  federation is paid for them, all or nothing: a transaction, dated `occurred_on` (today by
  default), with `amount` going out of the asset account `account_id` and into the account marked
  `federation_fees`. The licenses get that date as `processed_on`. They have to be of types the
  club processes, paid and not processed yet. Deleting the transaction later leaves them processed.
  - body: `license_ids*`, `account_id*`, `amount*`, `occurred_on`
  - returns: 200 `{processed, transaction_id}`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_date`, `invalid_price`,
    `unknown_account`, `account_not_asset`; 404 `not_found`; 409 `license_already_processed`,
    `license_not_processable`, `license_not_paid`, `no_federation_account`, `account_has_children`
- **PUT** `/licenses/{id}/payment` — *Admin*. Records the payment, in one of two ways. With
  `transaction_id` it ties the license to a transaction already in the accounting (it needs an
  entry on an `allows_licenses` account). With `account_id`, the asset account the money went
  into, it records the transaction itself: the price goes into that account and out of the
  income account that accepts licenses (`income_account_id` says which when several do), on
  `occurred_on` (today by default). Exactly one of the two is sent.
  - body: `transaction_id`, or `account_id*`, `income_account_id`, `occurred_on`
  - returns: 200 `License`
  - errors: 400 `invalid_id`, `invalid_body`, `missing_fields`, `invalid_date`,
    `unknown_transaction`, `unknown_account`, `account_not_asset`; 404 `not_found`;
    409 `nothing_to_pay`, `license_already_paid`, `transaction_not_for_licenses`,
    `no_license_account`, `income_account_required`, `not_a_license_account`,
    `account_has_children`
- **DELETE** `/licenses/{id}/payment` — *Admin*. Takes the payment back; the transaction stays.
  - returns: 200 `License`
- **GET** `/license-types` — *Admin*. Catalog of license types.
  - returns: 200 `[LicenseType]`
- **PUT** `/license-types/{id}` — *Admin*. The ages it is
  for and the types that can be extended into it (`extendable_from` is replaced as a whole; one
  extended into must cost more than its origin in every year both have a price, their own or the
  one that still holds from an earlier year).
  - body: `min_age`, `max_age`, `extendable_from`
  - returns: 200 `LicenseType`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_age_range`, `self_extension`,
    `invalid_license_type`; 404 `not_found`; 409 `extension_not_dearer`
- **PUT** `/license-types/{id}/prices/{year}` — *Admin*. What the club charges for the type from a
  calendar year on: it holds for the following years until another is set.
  - body: `price*`
  - returns: 200 `LicenseType`
  - errors: 400 `invalid_id`, `invalid_year`, `invalid_body`, `invalid_price`; 404 `not_found`;
    409 `extension_not_dearer`
- **DELETE** `/license-types/{id}/prices/{year}` — *Admin*. Removes the price set for that year
  (the years from it on cost what the latest earlier one says, or have none).
  - returns: 200 `LicenseType`
- **GET** `/users/{login}/leaves` — *The person themselves, admin or board*. Temporary leaves of a
  person.
  - returns: 200 `[Leave]`
- **POST** `/users/{login}/leaves` — *Admin*. Registers a temporary leave; it has to fall within a
  membership period.
  - body: `start_date*`, `end_date`, `reason`
  - returns: 201 `Leave`
  - errors: 400 `invalid_body`, `invalid_date`; 409 `outside_membership_period`,
    `overlapping_period`
- **PUT** `/leaves/{id}` — *Admin*. Corrects a temporary leave.
  - body: `start_date*`, `end_date`, `reason`
  - returns: 200 `Leave`
  - errors: 400 `invalid_id`, `invalid_date`; 409 `outside_membership_period`, `overlapping_period`
- **DELETE** `/leaves/{id}` — *Admin*. Deletes a temporary leave.
  - returns: 204
- **GET** `/board-members` — *Any baseline role*. Current board (Junta Directiva), with position and
  contact.
  - returns: 200 `[BoardMember]`
- **GET** `/board-members/history` — *Any baseline role*. Every term there has been on the Junta
  Directiva, past and present, newest start first. Name and position only: no email or phone.
  - returns: 200 `[BoardMember]` (`end_date` is the last day of a finished term)
- **GET** `/users/{login}/board-members` — *The person themselves, admin or board*. Board positions
  of a person.
  - returns: 200 `[BoardMember]`
- **POST** `/users/{login}/board-members` — *Admin*. Opens a board position.
  - body: `position*`, `start_date*`, `end_date` (omit for an open term; never before `start_date`)
  - returns: 201 `BoardMember`
  - errors: 400 `invalid_body`, `invalid_date`, `invalid_position`; 409 `overlapping_period`,
    `position_taken` (another person is president, secretary or treasurer in part of that time)
- **PUT** `/board-members/{id}` — *Admin*. Corrects the position or the dates, or closes it.
  - body: `position*`, `start_date*`, `end_date`
  - returns: 200 `BoardMember`
  - errors: 400 `invalid_id`, `invalid_position`, `invalid_date`; 409 `overlapping_period`,
    `position_taken`
- **DELETE** `/board-members/{id}` — *Admin*. Deletes a board position.
  - returns: 204

## Activities

- **GET** `/activities` — *Any baseline role*. Paged list, most recent first. `active=true` leaves
  only the ones that still need attention: those not cancelled that have not ended or ended less
  than a week ago (their `end_date` is later than seven days before today), and any (even over or
  cancelled) with a loan or rental of material not yet returned.
  - query: `active`, `order`, `limit`, `offset`
  - returns: 200 `[Activity]`
- **POST** `/activities` — *Any baseline role*. Creates an activity (with initial participants if
  wanted). The organizer is whoever creates it, unless admin or board name someone else.
  - body: `title*`, `type`, `start_date*`, `end_date*`, `description`, `visibility`,
    `participant_logins`, `leader_login`, `max_participants`, `place_ids`
  - returns: 201 `Activity`
  - errors: 400 `invalid_body`, `invalid_date`, `invalid_date_range`, `invalid_type`,
    `invalid_visibility`, `invalid_max_participants`, `unknown_participant`, `unknown_place`,
    `too_many_places`; 403 `forbidden`; 404
    `not_found`; 409 `not_a_member` (a participant who is not a member now), `activity_full` (more
    initial participants than `max_participants`), `duplicate_activity` (that title already starts
    that day)
- **GET** `/activities/{id}` — *Any baseline role*. One activity.
  - returns: 200 `Activity`
  - errors: 400 `invalid_id`
- **PATCH** `/activities/{id}` — *Organizer, admin or board*. Modifies an activity. Changing the
  organizer is only for admin or board. `cancelled: true` cancels it and `false` reactivates it (to
  take it out of sight without deleting it).
  - body: `title`, `type`, `start_date`, `end_date`, `description`, `cancelled`, `visibility`,
    `leader_login`, `max_participants` (a number, or `null` to take the limit off; left out, it
    stays)
  - returns: 200 `Activity`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_date`, `invalid_date_range`, `invalid_type`,
    `invalid_visibility`, `invalid_max_participants`, `invalid_status`; 403 `forbidden`; 404
    `not_found`; 409 `max_below_attendance` (a limit lower than the people going),
    `duplicate_activity`
- **DELETE** `/activities/{id}` — *Organizer, admin or board*. Deletes an activity, but only one
  with nothing attached: with participants, resources or material movements it is refused until
  those are removed. To take it out of sight without deleting it, cancel it with `PATCH`.
  - returns: 204
  - errors: 400 `invalid_id`; 403 `forbidden`; 404 `not_found`; 409 `activity_in_use`
- **GET** `/activities/{id}/participants` — *Any baseline role*. Participants.
  - returns: 200 `[Participant]`
  - errors: 400 `invalid_id`
- **POST** `/activities/{id}/participants` — *Depends on the visibility*. Sign up, or sign up
  another person. In a public one anybody can sign up anybody; in a private one only the organizer,
  admin, board or somebody already signed up (and so can sign themselves up). The participant keeps
  who signed them up and when. Only a member (a socio now) can be signed up, to any type of
  activity, federated or not.
  - body: `login`
  - returns: 204
  - errors: 400 `invalid_id`, `invalid_body`; 403 `forbidden` (a private activity, and the caller
    is none of those); 404 `not_found`; 409 `not_a_member`, `activity_full`
- **DELETE** `/activities/{id}/participants/{login}` — *Depends on the activity*. Leave the
  activity, or remove another person: admin or board, the organizer in a private one, or whoever
  signed that person up. Refused while that person still has guests in the activity.
  - returns: 204
  - errors: 400 `invalid_id`; 409 `has_guests`
- **GET** `/activities/{id}/places` — *Any baseline role*. The places of the catalogue the activity
  goes to, by name.
  - returns: 200 `[ActivityPlace]`
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/activities/{id}/places` — *The organizer, admin or board*. Makes the places of the
  activity exactly the ones given (an empty list clears them); a repeated id counts once. Telegram
  is told when the places change.
  - body: `place_ids*` (30 at most)
  - returns: 200 `[ActivityPlace]`, as they are now
  - errors: 400 `invalid_id`, `invalid_body`, `unknown_place`, `too_many_places`; 403 `forbidden`;
    404 `not_found`; 409 `place_in_memoria` (an entry of the memoria is about a place that would go)
- **GET** `/places/{id}/activities` — *Any baseline role*. The activities that went, or are to go,
  to a place: what has been done there, the latest first. Every activity is shown (a private one
  only limits who signs people up).
  - returns: 200 `[Activity]`
  - errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/activities/{id}/guests` — *Any baseline role*. Guests: people from outside the club who
  go to the activity, each with who of the club invites them.
  - returns: 200 `[Guest]`
- **POST** `/activities/{id}/guests` — *Whoever invites them (signed up to the activity), the
  organizer, admin or board*. Adds a guest. Whoever invites just gives the `name`; the organizer,
  admin and board also give `invited_by`, the login of the person signed up who invites them (a
  participant cannot name somebody else).
  - body: `name*`, `invited_by`
  - returns: 201 `Guest`
  - errors: 400 `invalid_id`, `invalid_body`, `invited_by_required`; 403 `forbidden`; 404
    `not_found`; 409 `inviter_not_signed_up`, `duplicate_guest`, `activity_full`
- **DELETE** `/activities/{id}/guests/{guestID}` — *Whoever invited them, the organizer, admin or
  board*. Removes a guest.
  - returns: 204
  - errors: 400 `invalid_id`; 403 `forbidden`; 404 `not_found`
- **GET** `/users/{login}/activities` — *Any baseline role*. Activity history of a person (as
  organizer or participant).
  - returns: 200 `[Activity]`
- **GET** `/users/{login}/places` — *Any baseline role*. The places a person has been to: those of
  the activities they organized or took part in that have started (today counts) and are not
  cancelled, each with how many such activities went there and when the last one ended, the most
  recently visited first.
  - returns: 200 `[VisitedPlace]`
  - errors: 404 `not_found`
- **GET** `/holidays` — *Any baseline role*. Club holidays that the calendar marks.
  - query: `year`
  - returns: 200 `[Holiday]`
- **POST** `/holidays` — *Admin or board*. Adds a holiday.
  - body: `date*`, `name*`
  - returns: 201 `Holiday`
  - errors: 400 `invalid_body`, `invalid_date`, `invalid_name`; 409 `duplicate_holiday`
- **DELETE** `/holidays/{id}` — *Admin or board*. Deletes a holiday.
  - returns: 204
  - errors: 400 `invalid_id`

## Activity memoria

The memoria (the write-up of an activity) is an ordered list of resources: text entries or uploaded
files (up to 25 MiB).

- **GET** `/activities/{id}/resources` — *Any baseline role*. Resources of the memoria, in order.
  - returns: 200 `[ActivityResource]`
  - errors: 400 `invalid_id`
- **POST** `/activities/{id}/resources` — *Admin, board, organizer or participant*. Adds a resource.
  Always `multipart/form-data`, the text one too.
  - body: `type*`, `title*`, `description`, `file`, `place_id` (the place the entry is about, one of
    the places of the activity)
  - returns: 201 `ActivityResource`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_type`, `title_required`,
    `description_required`, `file_required`, `place_not_in_activity`; 413 `file_too_large`
- **PUT** `/activities/{id}/resources/order` — *Admin, board, organizer or participant*. Replaces
  the whole order with the complete list of ids.
  - body: `resource_ids*`
  - returns: 200 `[ActivityResource]`
  - errors: 400 `invalid_id`, `invalid_body`; 409 `reorder_mismatch`
- **GET** `/activities/{id}/resources/{resourceID}` — *Any baseline role*. One resource.
  - returns: 200 `ActivityResource`
  - errors: 400 `invalid_id`; 404 `not_found`
- **PATCH** `/activities/{id}/resources/{resourceID}` — *Its author, admin or board*. Changes title,
  description or the place it is about (`null` takes it off; left out, it stays).
  - body: `title`, `description`, `place_id`
  - returns: 200 `ActivityResource`
  - errors: 400 `invalid_id`, `invalid_body`, `place_not_in_activity`, `description_not_allowed`,
    `invalid_fields`
- **DELETE** `/activities/{id}/resources/{resourceID}` — *Its author, admin or board*. Deletes the
  resource and its file.
  - returns: 204
  - errors: 400 `invalid_id`
- **GET** `/activities/{id}/resources/{resourceID}/file` — *Any baseline role*. Bytes of a
  resource's file (`?download=1` to download it).
  - query: `download`
  - errors: 400 `not_a_file`

## Material

- **GET** `/material/items` — *Any baseline role*. Catalog of material.
  - returns: 200 `[Item]`
- **POST** `/material/items` — *Admin, board or material*. Adds an item of a type (Cuerda and Saca
  make a rope and a bag; any other type, general material).
  - body: `type_id*`, `brand`, `model`, `code`, `description`, `acquired_at`, `total_quantity`,
    `loanable`, `rental_price_per_week`, `sale_price`, `color`, `rope_type`, `diameter_mm`,
    `manufacture_year`, `length_m`, `bag_type`, `capacity_liters`, `attributes`. `color` is optional
    (at most 40 characters, blank counts as none) and only for a rope or a bag, whose name it joins
    in the lists. `brand` and `code` are required for a rope or bag and optional for general
    material, and `model` is required for a rope and optional for the rest; a `model` needs a
    `brand` (blank text counts as no value). The `description` of general material is required only
    if its type says so (`description_required`). `attributes` are the values for the type's
    attributes, `[{attribute_id, option_id | value}]` (`option_id` for an enum attribute, `value`
    for a text one; a blank value counts as none): every required attribute of the type must have
    one, and only a general type has attributes. No two items can be exactly the same (type, brand,
    model, code, description and attributes; the quantity is not part of it): more units of an
    item are an acquisition
  - returns: 201 `Item`
  - errors: 400 `invalid_body`, `unknown_type`, `invalid_date`, `single_unit_item`,
    `invalid_item_fields`, `model_without_brand`, `invalid_item_code`, `color_too_long`,
    `item_description_required`, `missing_attribute`, `invalid_attribute` (an attribute that is not
    the type's, given twice, an option of another attribute, a value of the wrong kind);
    409 `duplicate_item_code`, `duplicate_material`
- **PUT** `/material/items/{id}` — *Admin, board or material*. Edits an item: replaces every
  editable field with the body's (the brand, model, code, description, attributes, `loanable`,
  prices, the `color` and the rope or bag fields of its kind). General material can change its type
  (`type_id`, which may be left out to keep it), but only to another general one: a rope or a bag
  stays Cuerda or Saca and nothing becomes one of them (`kind_change`). The quantities, which only
  movements change, are not editable (a `total_quantity` in the body is ignored).
  - body: the same as creating, without `acquired_at` and `total_quantity`, and with `type_id`
    optional
  - returns: 200 `Item`
  - errors: 400 `invalid_id`, `invalid_body`, `unknown_type`, `kind_change`, `invalid_item_fields`,
    `model_without_brand`, `invalid_item_code`, `color_too_long`, `item_description_required`,
    `missing_attribute`, `invalid_attribute`; 404 `not_found`; 409 `duplicate_item_code`,
    `duplicate_material`
- **DELETE** `/material/items/{id}` — *Admin*. Deletes an item that has no
  history: the acquisition it was created with goes with it, but any other movement (a loan, a
  rental, a sale, more stock, a loss...) makes it refuse.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `item_has_movements`
- **GET** `/material/types` — *Any baseline role*. Types of material in the order an admin has set
  (Cuerda and Saca start first; a new type goes last), each with its attributes and their options.
  - returns: 200 `[MaterialType]`
- **POST** `/material/types` — *Admin*. Adds a type (always general; the name is trimmed), with no
  attributes yet.
  - body: `name*`, `description_required` (default `true`)
  - returns: 201 `MaterialType`
  - errors: 400 `invalid_body` (blank name); 409 `duplicate_type`
- **PUT** `/material/types/order` — *Admin*. Sets the order of the types, which is also the order
  of the "Tipo" list of the item form and of the items in the catalog. Cuerda and Saca can be moved
  too.
  - body: `type_ids*`: every type, once each
  - returns: 200 `[MaterialType]`
  - errors: 400 `invalid_body` (the list is not exactly the types)
- **PATCH** `/material/types/{id}` — *Admin*. Renames a type and/or says whether the description of
  its items is required (a field left out stays as it is; at least one is needed). Its items
  follow. Making the description required leaves the items without one as they are: they show as
  `incomplete` until edited.
  - body: `name`, `description_required`
  - returns: 200 `MaterialType`
  - errors: 400 `invalid_id`, `invalid_body`; 404 `not_found`; 409 `duplicate_type`, `fixed_type`
    (Cuerda and Saca)
- **DELETE** `/material/types/{id}` — *Admin*. Deletes a type no item has, with its attributes and
  their options.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `type_in_use`, `fixed_type`
- **POST** `/material/types/{id}/attributes` — *Admin*. Adds an attribute at the end of a general
  type's list: free text (`text`) or one of a list of options (`enum`), required or optional. The
  data type cannot change afterwards.
  - body: `name*`, `data_type*` (`text` or `enum`), `required` (default `false`), `options` (a list
    of labels, only for `enum`)
  - returns: 201 `MaterialAttribute`
  - errors: 400 `invalid_id`, `invalid_body`; 404 `not_found`; 409 `duplicate_attribute`,
    `duplicate_option`, `fixed_type`
- **PUT** `/material/types/{id}/attributes/order` — *Admin*. Sets the order of the type's
  attributes, which is the order of their values in an item's name.
  - body: `attribute_ids*`: every attribute of the type, once each
  - returns: 200 `MaterialType`
  - errors: 400 `invalid_id`, `invalid_body`; 404 `not_found`
- **PATCH** `/material/attributes/{id}` — *Admin*. Renames an attribute and/or makes it required or
  optional (a field left out stays as it is; at least one is needed). Making it required leaves
  the items without a value as they are (`incomplete`).
  - body: `name`, `required`
  - returns: 200 `MaterialAttribute`
  - errors: 400 `invalid_id`, `invalid_body`; 404 `not_found`; 409 `duplicate_attribute`
- **DELETE** `/material/attributes/{id}` — *Admin*. Deletes an attribute and the value every item of
  the type has for it; refused if that would leave two items exactly the same.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `would_duplicate_items`
- **POST** `/material/attributes/{id}/options` — *Admin*. Adds an option to an enum attribute.
  - body: `label*`
  - returns: 201 `MaterialAttributeOption`
  - errors: 400 `invalid_id`, `invalid_body` (blank label, or not an enum attribute);
    404 `not_found`; 409 `duplicate_option`
- **PATCH** `/material/options/{id}` — *Admin*. Renames an option; the items that have it follow.
  - body: `label*`
  - returns: 200 `MaterialAttributeOption`
  - errors: 400 `invalid_id`, `invalid_body`; 404 `not_found`; 409 `duplicate_option`
- **DELETE** `/material/options/{id}` — *Admin*. Deletes an option no item has.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `option_in_use`
- **GET** `/material/items/{id}/movements` — *Any baseline role*. Movement history of an item.
  - returns: 200 `[Movement]`
  - errors: 400 `invalid_id`
- **GET** `/material/movements` — *Admin, board or material*. Movements: the active ones by default,
  or all those of an activity with `activity_id`.
  - query: `status`, `activity_id`
  - returns: 200 `[Movement]`
  - errors: 400 `invalid_activity_id`
- **POST** `/material/movements` — *Admin, board or material*. Records a movement (loan, rental,
  sale, joining, write-off, return).
  - body: `item_id*`, `login`, `type*`, `quantity`, `transacted_at`, `activity_id`, `notes`,
    `account_id`. **A sale or a rental that costs something is recorded in accounting**: the price
    of the item times `quantity` (a rental charges its first week) goes into `account_id`, an
    `asset` account, and out of the income account marked `material_sale` or `material_rental`, in
    one transaction written together with the movement (its `transaction_id`). `account_id` is
    required for those (400 `account_required`) and ignored by the other types; what costs nothing
    needs no account and records nothing
  - returns: 201 `Movement`
  - errors: 400 `invalid_body`, `invalid_date`, `invalid_type`, `login_required`,
    `recipient_not_allowed`, `activity_required`, `account_required`, `unknown_account`,
    `account_not_asset`; 404 `not_found`; 409 `insufficient_stock`,
    `not_loanable`, `not_rentable`, `not_sellable`, `single_unit_item`, `return_exceeds_loaned`,
    `recipient_not_member` (a loan or a rental for somebody who is not a member now),
    `recipient_not_member_or_former` (a sale for somebody who is neither a member nor a former one),
    `account_has_children`, `no_material_account` (no account is marked for the rentals or the
    sales of material)
- **DELETE** `/material/movements/{id}` — *Admin*. Deletes a movement recorded by mistake. Stock is
  what the movements add up to, so it is refused when others depend on it: a negative stock (an
  acquisition or a return that later sales or loans were made on) or, for some activity, more
  returned than lent. The item's status is recomputed (deleting the sale that emptied it makes it
  available again). The transaction a sale or rental recorded is deleted with it, unless it has
  files attached.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `movement_needed`, `transaction_has_files`
- **POST** `/material/movements/{id}/return` — *Admin, board or material*. Closes an open rental.
  - returns: 200 `Movement`
  - errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/users/{login}/material/movements` — *The person themselves, admin, board or material*.
  Purchases, rentals and loans of a person.
  - returns: 200 `[Movement]`

## Library

The club's library: books, magazines, maps, topographies… (not the document archive below). A row is
one copy of an item. Every member reads everything about an item, including whether it is available,
but never who has it; admin, board and the `biblioteca` role create and change items and their
covers; admin, board, `biblioteca` and `material` read and record the loans. Whatever `biblioteca`
can do, board can do.

- **GET** `/library/types` — *Any baseline role*. The types of item (Libro, Revista, Mapa,
  Topografía, Otro and whatever has been added), in the order they were added, each with the number
  of items that have it.
  - returns: 200 `[LibraryType]`
- **POST** `/library/types` — *Admin, board or biblioteca*. Adds a type.
  - body: `name*` (at most 60 characters; unique ignoring case)
  - returns: 201 `LibraryType`
  - errors: 400 `invalid_body`, `type_name_required`, `type_name_too_long`; 409
    `duplicate_library_type`
- **PUT** `/library/types/{id}` — *Admin, board or biblioteca*. Renames a type.
  - body: `name*`
  - returns: 200 `LibraryType`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`
- **DELETE** `/library/types/{id}` — *Admin, board or biblioteca*. Deletes a type no item has.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `library_type_in_use`
- **GET** `/library/items` — *Any baseline role*. Every item, by title, each with its type,
  `acquired_on`, `ended_on` and `end_reason`, `available`, `has_cover` and the number of its
  comments and files.
  - returns: 200 `[LibraryItem]`
- **POST** `/library/items` — *Admin, board or biblioteca*. Adds an item.
  - body: `type_id*` (a type of `/library/types`), `title*`, `author`, `publisher`, `year` (1000 to
    2200), `isbn`, `location` (where it is in the club's rooms), `description`; blank text counts as
    no value; `acquired_on*` (the day the club got it), and `ended_on` with `end_reason` (`lost`,
    `withdrawn` or `sold`) if it has left the library for good: both or none, and no date in the
    future or `ended_on` before `acquired_on`
  - returns: 201 `LibraryItem`
  - errors: 400 `invalid_body`, `type_required`, `unknown_library_type`, `title_required`,
    `invalid_item_year`, `acquired_on_required`, `invalid_date`, `invalid_item_dates`,
    `invalid_end_reason`, `end_incomplete`
- **GET** `/library/items/{id}` — *Any baseline role*. One item.
  - returns: 200 `LibraryItem`
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/library/items/{id}` — *Admin, board or biblioteca*. Replaces every field of the item
  (what is left out is cleared).
  - body: the same as creating
  - returns: 200 `LibraryItem`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`; 409 `item_on_loan` (it cannot leave
    while it is out). The dates also have to agree with its loans: `acquired_on` no later than its
    first loan and `ended_on` no earlier than its last lend or return (400 `invalid_item_dates`)
- **DELETE** `/library/items/{id}` — *Admin, board or biblioteca*. Deletes an item that has never
  been lent, with its comments and files.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `item_has_loans`
- **GET** `/library/items/{id}/comments` — *Any baseline role*. The comments, oldest first.
  - returns: 200 `[LibraryComment]`
  - errors: 400 `invalid_id`
- **POST** `/library/items/{id}/comments` — *Any baseline role*. Adds a comment (at most 2000
  characters).
  - body: `body*`
  - returns: 201 `LibraryComment`
  - errors: 400 `invalid_id`, `invalid_body`, `comment_required`, `comment_too_long`; 404
    `not_found`
- **DELETE** `/library/items/{id}/comments/{commentId}` — *Its author, admin, board or biblioteca*.
  - returns: 204
  - errors: 400 `invalid_id`; 403 `not_yours`; 404 `not_found`
- **GET** `/library/items/{id}/resources` — *Any baseline role*. The files of the item that are not
  its cover (photos, documents, topographies, scans), oldest first.
  - returns: 200 `[LibraryResource]`
  - errors: 400 `invalid_id`
- **POST** `/library/items/{id}/resources` — *Any baseline role*. Attaches a file,
  `multipart/form-data` with `file` (10 MiB at most) and an optional `title`. The type is decided
  from the bytes.
  - returns: 201 `LibraryResource`
  - errors: 400 `invalid_id`, `invalid_body`, `file_required` (none or empty),
    `file_title_too_long`; 404 `not_found`; 413 `file_too_large`
- **GET** `/library/items/{id}/resources/{resourceId}/file` — *Any baseline role* (the session
  cookie is accepted too). The raw bytes: a PDF or an image is shown in the page, anything else is
  downloaded (`?download=1` forces it), and none can run as part of the intranet.
  - errors: 400 `invalid_id`; 404 `not_found`
- **DELETE** `/library/items/{id}/resources/{resourceId}` — *Whoever attached it, admin, board or
  biblioteca*. The cover is not removed this way.
  - returns: 204
  - errors: 400 `invalid_id`; 403 `not_yours`; 404 `not_found`
- **GET** `/library/items/{id}/cover` — *Any baseline role* (the session cookie is accepted too, so
  that an `<img>` can point at it). The cover, an image.
  - errors: 400 `invalid_id`; 404 `not_found` (the item has no cover)
- **PUT** `/library/items/{id}/cover` — *Admin, board or biblioteca*. Sets the cover, in place of
  the one there was: `multipart/form-data` with `file`, which has to be an image.
  - returns: 200 `LibraryResource`
  - errors: 400 `invalid_id`, `invalid_body`, `file_required`, `cover_not_image`; 404 `not_found`;
    413 `file_too_large`
- **DELETE** `/library/items/{id}/cover` — *Admin, board or biblioteca*. Takes the cover off.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/library/loans` — *Admin, board, biblioteca or material*. The loans of every item, newest
  first: those still out by default, all of them with `?status=all`.
  - returns: 200 `[LibraryLoan]`
  - errors: 400 `invalid_status`
- **GET** `/library/items/{id}/loans` — *Admin, board, biblioteca or material*. The history of one
  item.
  - returns: 200 `[LibraryLoan]`
  - errors: 400 `invalid_id`; 404 `not_found`
- **POST** `/library/items/{id}/loans` — *Admin, board, biblioteca or material*. Lends the item to a
  member (somebody who is a member now).
  - body: `login*`, `lent_at` (a date, today by default; never in the future, and not before the
    item was acquired), `notes`
  - returns: 201 `LibraryLoan`
  - errors: 400 `invalid_id`, `invalid_body`, `loan_login_required`, `invalid_date`,
    `invalid_dates`; 404 `not_found`; 409 `item_not_available` (it is out),
    `item_ended` (it has left the library), `loan_recipient_not_member`
- **POST** `/library/items/{id}/loans/{loanId}/return` — *Admin, board, biblioteca or material*.
  Records that the item is back.
  - body: optional; `returned_at` (a date, today by default; not before the loan began, never in the
    future)
  - returns: 200 `LibraryLoan`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_date`, `invalid_dates`; 404 `not_found`; 409
    `loan_already_returned`
- **DELETE** `/library/items/{id}/loans/{loanId}` — *Admin*. Deletes a loan recorded by mistake.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`

## Places

The club's catalogue of places: caves and shafts, canyons, via ferratas, huts… A place has a type,
one main coordinate and any number of other points. Any member reads, creates and changes places and
their points (the API says who created each place and who changed it last, and when); deleting a
place is for admin and board, and the types of place and the geologies of the caves are managed by
admin alone. Coordinates are WGS84 latitude and longitude, in degrees, and an altitude, when it is
known, in metres above sea level.

- **GET** `/places/types` — *Any baseline role*. The types of place (the cavities, the canyons and
  then the general ones, each in the order they were added), each with its `kind` (`cave` for
  Cavidad, `canyon` for Cañón, `general` for the rest), whether its places have a state
  (`has_state`) and the number of places that have it.
  - returns: 200 `[PlaceType]`
- **POST** `/places/types` — *Admin*. Adds a general type (Cavidad and Cañón are fixed).
  - body: `name*` (unique ignoring case), `has_state` (false if left out: whether its places have a
    state; it cannot be changed afterwards)
  - returns: 201 `PlaceType`
  - errors: 400 `invalid_body`, `place_type_name_required`; 409 `duplicate_place_type`
- **PUT** `/places/types/{id}` — *Admin*. Renames a general type.
  - body: `name*`
  - returns: 200 `PlaceType`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`; 409 `fixed_place_type`
- **DELETE** `/places/types/{id}` — *Admin*. Deletes a general type no place has.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `fixed_place_type`, `place_type_in_use`
- **GET** `/places/subtypes` — *Any baseline role*. What a cavity is (Cueva, Sima, Torca, Mina,
  Abrigo and whatever has been added), in the order they were added, each with the number of places
  that have it.
  - returns: 200 `[PlaceSubtype]`
- **POST** `/places/subtypes` — *Admin*. Adds a subtype.
  - body: `name*` (unique ignoring case)
  - returns: 201 `PlaceSubtype`
  - errors: 400 `invalid_body`, `subtype_name_required`; 409 `duplicate_subtype`
- **PUT** `/places/subtypes/{id}` — *Admin*. Renames a subtype (none is fixed).
  - body: `name*`
  - returns: 200 `PlaceSubtype`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`
- **DELETE** `/places/subtypes/{id}` — *Admin*. Deletes a subtype no place has.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `subtype_in_use`
- **GET** `/places/geologies` — *Any baseline role*. What a cave can be formed in (Caliza, Yeso,
  Hielo, Lava, Dolomía, Mármol, Sal, Arenisca, Cuarcita, Conglomerado, Granito and whatever has been
  added), in the order they were added, each with the number of places that have it.
  - returns: 200 `[PlaceGeology]`
- **POST** `/places/geologies` — *Admin*. Adds a geology.
  - body: `name*` (unique ignoring case)
  - returns: 201 `PlaceGeology`
  - errors: 400 `invalid_body`, `geology_name_required`; 409 `duplicate_geology`
- **PUT** `/places/geologies/{id}` — *Admin*. Renames a geology (none is fixed).
  - body: `name*`
  - returns: 200 `PlaceGeology`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`
- **DELETE** `/places/geologies/{id}` — *Admin*. Deletes a geology no place has.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `geology_in_use`
- **GET** `/places` — *Any baseline role*. Every place, by name (ignoring case), unpaginated, with
  what a table and its filters need: no long texts and no other points (those are in
  `GET /places/{id}`), and where it is (`where`, `area_ids`).
  - returns: 200 `[PlaceListItem]`
- **POST** `/places` — *Any baseline role*. Adds a place.
  - body: `type_id*`, `name*`, `lat*` and `lon*` (the main coordinate: -90 to 90 and -180 to 180)
    and `altitude_m` (its altitude in metres above sea level, -500 to 9000, optional), `alt_names`
    (a list of the other names it is known by: trimmed, without blanks or repeats ignoring case, 20
    at most of 200 characters each), `area_id*` (the most specific zone it is in, of `/areas`: at
    least the country), `access` (how to get there), `description`, and what depends on the type:
    `state` only for a type that has one (`has_state`: Cavidad, Cañón and Vía ferrata do), `open`
    by default (it can be visited freely; `permit_required`: a permit has to be asked for;
    `tourist`: it is run as an attraction and has to be paid for; `closed`); `subtype_id*` (of
    `/places/subtypes`: cueva, sima…), `system_id` (of `/systems`: the system it is in, optional),
    `depth_m` and `horizontal_length_m` (metres) and
    `geology_id` (of `/places/geologies`: what it is formed in) only for a cavity, and
    `technical_sheet` (what has to be installed to go through it) for a cavity or a canyon. Blank
    text counts as no value. `osm_type` and `osm_id` (both or neither: `node`, `way` or `relation`
    and its id) make the place an element of the OpenStreetMap mirror (`GET /osm/elements`), which
    has to be in it and at most one place may be; only creating reads them, an edit leaves them as
    they were. The element then stops being offered as a candidate on the map.
  - returns: 201 `Place`
  - errors: 400 `invalid_body`, `place_name_required`, `place_type_required`, `unknown_place_type`,
    `place_area_required`, `unknown_area`, `invalid_place_state`, `invalid_coordinates`,
    `invalid_altitude`, `unknown_geology`, `place_subtype_required` (a cavity with no subtype),
    `unknown_subtype`, `invalid_alt_names`, `unknown_system` (a `system_id` that is not there),
    `invalid_place_measure` (negative, or above 20000 m of depth or 2000000 m of length),
    `invalid_place_fields` (a subtype, a measure or a geology of a place that is not a cavity, a
    technical sheet of one that is neither a cavity nor a canyon, or a state of a type that has
    none), `unknown_osm_element` (not in the mirror, or only the type or only the id); 409
    `osm_element_in_use` (another place already is that element)
- **GET** `/places/{id}` — *Any baseline role*. One place with its points.
  - returns: 200 `Place`
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/places/{id}` — *Any baseline role*. Replaces every field of the place (what is left out
  is cleared), its type included, which may be any: the fields have to fit the kind of the new one.
  Its other points are not touched.
  - body: the same as creating
  - returns: 200 `Place`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`
- **PATCH** `/places/{id}` — *Any baseline role*. Changes only the fields the body names and leaves
  the rest as it is: a field that is left out is not touched, and one given as `null` is cleared (if
  it may be empty). The place that results has to be valid, with the same checks as a whole edit
  (so taking the subtype off a cavity is refused, and so is a new type whose kind does not fit the
  fields that stay). It is made on the place as it is when it is saved: if somebody saves the place
  between the read and the write, it starts again on the new one, up to three times. No `osm_type`
  or `osm_id` (the element is changed with its own routes).
  - body: any of the fields of creating, at least one
  - returns: 200 `Place`
  - errors: as creating, plus 400 `invalid_id`, `invalid_body` (malformed, no field, an unknown
    field or one of the wrong type); 404 `not_found`; 409 `concurrent_update`
- **DELETE** `/places/{id}` — *Admin or board*. Deletes a place with its points and its files,
  unless an activity went to it.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/places/{id}/settings/visibility` — *Admin or board*. Says how open the place is: the
  three levels and the lock, all at once (the path is not `/places/{id}/visibility`, which would
  clash with `/places/types/{id}` in the router). A place is `club` at every level until somebody
  opens it. It is a change of the place like any other (`updated_by`, `updated_at`) and it is
  announced.
  - body: `place*`, `location*`, `content*` (each `club` or `public`) and `protected*` (a boolean):
    see `PlaceVisibility`
  - returns: 200 `Place`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_place_visibility` (a level that is neither),
    `visibility_too_open` (the location or the content more open than the place),
    `place_protected` (something public on a protected place); 403 `forbidden`; 404 `not_found`
- **PUT** `/places/{id}/links/osm` — *Any baseline role*. Says which element of the OpenStreetMap
  mirror the place is, instead of the one it was, if any: nothing else of the place changes (but
  `updated_by` and `updated_at`). The element stops being a candidate on the map. (The path is not
  `/places/{id}/osm`, which would clash with `/places/types/{id}` in the router.)
  - body: `osm_type*` (`node`, `way` or `relation`), `osm_id*`
  - returns: 200 `Place`
  - errors: 400 `invalid_id`, `invalid_body`, `unknown_osm_element` (not in the mirror, or a type
    that is not one, or an id that is not positive); 404 `not_found`; 409 `osm_element_in_use`
    (another place already is that element)
- **DELETE** `/places/{id}/links/osm` — *Any baseline role*. Says the place is not an element of
  OpenStreetMap any more; the element stays in the mirror, and is a candidate again. Doing it on a
  place that has none is no error.
  - returns: 200 `Place`
  - errors: 400 `invalid_id`; 404 `not_found`
- **POST** `/places/{id}/links/osm/review` — *Any baseline role*. Says that somebody has looked at
  what changed in the element of the place: what the element is now becomes what the place has seen
  of it, so `osm_changes` is empty until it changes again. Nothing else changes, not even
  `updated_at`.
  - returns: 200 `Place`
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `place_not_linked`
- **POST** `/places/{id}/points` — *Any baseline role*. Adds one of the other points of a place.
  Adding, changing or removing one counts as a change of the place (`updated_by`, `updated_at`).
  - body: `kind*` (`parking`, `approach`, `waypoint`, `access` or `other`), `lat*`, `lon*`,
    `altitude_m` (-500 to 9000, optional), `name`, `note`
  - returns: 201 `PlacePoint`
  - errors: 400 `invalid_id`, `invalid_body`, `invalid_point_kind`, `invalid_coordinates`,
    `invalid_altitude`; 404 `not_found`
- **PUT** `/places/{id}/points/{pointId}` — *Any baseline role*. Replaces every field of a point.
  - body: the same as creating
  - returns: 200 `PlacePoint`
  - errors: as creating; 404 `not_found` (also for a point of another place)
- **DELETE** `/places/{id}/points/{pointId}` — *Any baseline role*. Removes a point.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `place_has_activities`
- **GET** `/places/{id}/files` — *Any baseline role*. The files of a place (photos, topographies,
  permits, documents), oldest first.
  - returns: 200 `[PlaceFile]`
  - errors: 400 `invalid_id`; 404 `not_found`
- **POST** `/places/{id}/files` — *Any baseline role*. Attaches a file. Like a point, it counts as a
  change of the place (`updated_by`, `updated_at`).
  - body: multipart form, `file*` (10 MiB at most) and `title` (a caption, 200 characters at most)
  - returns: 201 `PlaceFile`
  - errors: 400 `invalid_id`, `invalid_body`, `file_required`, `file_title_too_long`;
    404 `not_found`; 413 `file_too_large`
- **GET** `/places/{id}/files/{fileId}/file` — *Any baseline role; the session cookie is accepted
  too*. The bytes. A PDF or an image (decided from its bytes) is shown by the browser, anything else
  is downloaded and sandboxed; `?download=1` forces a download.
  - errors: 400 `invalid_id`; 404 `not_found`
- **DELETE** `/places/{id}/files/{fileId}` — *Whoever attached it, admin or board*.
  - returns: 204
  - errors: 400 `invalid_id`; 403 `place_file_not_yours`; 404 `not_found`

## Public places

The read-only face of the catalogue, for people who are not signed in (the site «Cuevas y simas»,
at its own domain, is made of it). It is a group of routes and a package of its own
(`internal/publicplaces`), so what it says is only what is written here. No token is anonymous; a
valid bearer token is the person, who sees what their visibility allows (a member of the club sees
more); an invalid one is 401, never the public answer.

- **GET** `/public/places` — *Anybody*. The places that the viewer may know exist, by name. A place
  whose level `place` is closed to them is not in it (see `PlaceVisibility`).
  - returns: 200 `[PublicPlaceListItem]`
  - errors: 401 `unauthorized`; 429 `rate_limited`
- **GET** `/public/places/{id}` — *Anybody*. One place as the viewer may see it. One that is closed
  to them and one that does not exist give the same 404.
  - returns: 200 `PublicPlace`
  - errors: 400 `invalid_id`; 401 `unauthorized`; 404 `not_found`; 429 `rate_limited`

Each address may ask 120 times a minute (`PublicRateLimit` and `PublicRateWindow`, in the
configuration). Without a token the answer carries `Cache-Control: public, max-age=60,
stale-while-revalidate=300`, so that a cache in front may keep it; with one, `private, no-store`;
and it always has `Vary: Authorization`.

### `PublicPlaceListItem`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `alt_names` | `[text]` |
| `type` | text: what it is (Cavidad, Cañón…) |
| `subtype` | text: what a cavity is (cueva, sima…); left out for the rest |
| `state` | `open`, `permit_required`, `tourist` or `closed`; left out if its type has none |
| `where` | text: the zone and the ones it is in, from the most specific to the country |
| `zone_ids` | `[integer]`: those zones, the country first |
| `measures` | `{depth_m, horizontal_length_m, geology}`; left out if it has none |
| `coordinates` | `{lat, lon, altitude_m}`; **left out** if the viewer may not see the location |

### `PublicPlace`

Everything of a `PublicPlaceListItem`, and:

| Field | Type |
|---|---|
| `zones` | `[{id, kind, name}]`: the zone and the ones it is in, the country first |
| `location` | `{points: [{kind, name, lat, lon, altitude_m, note}], access}`; left out if the viewer may not see the location |
| `content` | `{description, technical_sheet}`; left out if the viewer may not see the content |

A part that depends on the visibility is **absent**, never empty or zero, when the viewer may not see
it. Never in these answers, whatever the place has: who wrote it and when, the activities that went
there, the OpenStreetMap element, the visibility itself, the files, the system it is in and anything
of the club's own identifiers.

## Systems

A system is a group of cavities that are connected underground: a name, a description and files of
its own, and the cavities that form it (each is a place of its own, in at most one system, and only
a cavity can be in one). Any member reads, creates and changes systems and sets their cavities and
files; deleting one is for admin and board.

- **GET** `/systems` — *Any baseline role*. Every system by name (ignoring case), each with its
  cavities by name.
  - returns: 200 `[SystemListItem]`
- **POST** `/systems` — *Any baseline role*. Creates a system.
  - body: `name*` (at most 200 characters, unique ignoring case), `description`
  - returns: 201 `System`
  - errors: 400 `invalid_body`, `system_name_required`, `system_name_too_long`; 409
    `duplicate_system`
- **GET** `/systems/{id}` — *Any baseline role*. One system with its cavities, each with everything
  about it (what `GET /places` has of a place and its `access`, `description`, `technical_sheet`,
  its own `files` and its other `points`).
  - returns: 200 `System`
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/systems/{id}` — *Any baseline role*. Replaces the name and the description.
  - body: the same as creating
  - returns: 200 `System`
  - errors: as creating, plus 400 `invalid_id`; 404 `not_found`
- **DELETE** `/systems/{id}` — *Admin or board*. Deletes a system with its files; its cavities stay,
  in no system.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`
- **PUT** `/systems/{id}/places` — *Any baseline role*. Makes the cavities of the system exactly the
  given ones: the others are left in no system, and one that was in another system moves to this.
  A repeated id counts once, and a refused change changes nothing.
  - body: `place_ids*`
  - returns: 200 `[SystemPlaceRef]`, the cavities as they are now
  - errors: 400 `invalid_id`, `invalid_body`, `unknown_place`, `not_a_cavity`; 404 `not_found`
- **GET** `/systems/{id}/files`, **POST** `/systems/{id}/files`, **GET**
  `/systems/{id}/files/{fileId}/file` and **DELETE** `/systems/{id}/files/{fileId}` — *As the files
  of a place*: the photos and documents of the system, with the same body, limits, errors and
  permissions (whoever attached a file, admin and board remove it). They are `PlaceFile`s with a
  `system_id`.

A cavity says which system it is in with `system_id` when it is created or edited (`POST` and
`PUT /places`), and `GET /places` and `GET /places/{id}` give `system_id` and `system`.

## OpenStreetMap elements

Read-only access to the local mirror of OpenStreetMap (`docs/osm-integration.md`): the caves,
canyons, mines, huts and via ferratas that `cmd/osmsync` loads from Geofabrik's extracts. Any
baseline role reads; nothing here changes the mirror, and nothing in these requests goes to
OpenStreetMap.
  - errors: 400 `invalid_id`

- **GET** `/osm/elements` — *Any baseline role*. The elements inside a box, for a map: those not
  marked as gone, the club's own activity first (caves, canyons and mines, then huts and via
  ferratas), at most 1,500; `truncated` says there were more, so the box is too wide. The answer is
  kept by the browser for five minutes.
  - query: `bbox*` (`south,west,north,east`, in degrees; a `west` greater than `east` is a box
    across the antimeridian), `category` (a comma-separated list of `cave`, `canyon`, `mine`,
    `hut`, `via_ferrata`; all if left out)
  - returns: 200 `{elements: [OsmPoint], truncated}`, an empty list when there is nothing
  - errors: 400 `invalid_bbox` (missing, not four numbers, out of range, or south above north);
    400 `invalid_osm_category`
- **GET** `/osm/elements/{type}/{id}` — *Any baseline role*. One element with all its tags and its
  outline, which a map asks for when the point is chosen.
  - returns: 200 `OsmElement`
  - errors: 400 `invalid_osm_element` (a type that is not `node`, `way` or `relation`), 400
    `invalid_id`; 404 `not_found`
- **GET** `/osm/nearby` — *Any baseline role*. The elements near a point that are not yet a place,
  for linking a place of the catalogue to one (`PUT /places/{id}/links/osm`): those whose name looks
  like `name` first (`exact`: the same name ignoring case, accents and punctuation; `similar`: one
  holds the other, or they share a word that is not a generic one like "cueva" or "sima"), then the
  nearest, at most 30.
  - query: `lat*`, `lon*`, `radius` (metres, 500 by default, 2000 at most), `name`, `category`
    (as in `/osm/elements`, all if left out)
  - returns: 200 `{elements: [OsmCandidate]}`
  - errors: 400 `invalid_bbox` (the point is not valid), `invalid_radius`, `invalid_osm_category`
- **GET** `/osm/search` — *Any baseline role*. The elements whose name holds the words of a text, to
  find the one a person knows the name of and make a place of it. Case, accents and punctuation do
  not count ("Cova d'Arta" is "cova d arta"), the words may come in any order, and the other names
  of an element (`alt_name`, `name:es`) count too. The best come first: the same name, then those
  that start with the text, then those that have all its words, then those that only hold them
  inside another word, and in each the club's own activity first (caves, canyons, mines, huts, via
  ferratas) and the shorter name; at most 20. The elements that are already a place are left out,
  and so are those gone from OpenStreetMap.
  - query: `q*` (at most 200 characters; one letter, or nothing, finds nothing), `category` (as in
    `/osm/elements`, all if left out)
  - returns: 200 `{elements: [OsmPoint]}`
  - errors: 400 `invalid_osm_query` (too long), `invalid_osm_category`

## Zones

The tree of zones that says where a place is: the 195 states of the United Nations (its 193 members
and its two observers, all seeded) and, below each, whatever its administrative divisions are. For
Spain they are seeded too: the autonomous communities, the provinces and the municipalities of the
INE. A territory that is not a state (Gibraltar, Bermuda, Greenland…) is seeded too, with kind
"Territorio" and its ISO code, below the state that administers it; Antarctica, Western Sahara and
Taiwan, which no state administers or whose administrator is disputed, are zones of that kind with
no zone above them. Nothing in the API knows the levels: each zone has a `kind`, a text that names
its level ("Provincia"), and a place points at the most specific zone it is in. Any member reads the
zones and adds one below another when it is missing; renaming, merging and deleting them is for
admin alone.

- **GET** `/areas` — *Any baseline role*. Three questions, by the query:
  - nothing: the countries, by name;
  - `?parent_id=`: the zones directly below one, by name (404 `not_found` if there is no such zone);
  - `?search=` (with `&limit=`, 20 by default and 50 at most): the zones whose name contains the
    text, ignoring case, accents and punctuation ("coruna" finds "A Coruña"), the exact ones first,
    each with its `ancestors`. An empty text finds nothing.
  - returns: 200 `[Area]`
  - errors: 400 `invalid_id` (a `parent_id` that is not a number); 404 `not_found`
- **GET** `/areas/locate` — *Any baseline role*. Proposes the zone a point is in, asking a Nominatim
  instance (OpenStreetMap's geocoder): the municipality by the INE code of its `ref:ine` (only in
  Spain) when the seed has it, else the country by its ISO code. It is a help, not a fact; the
  answer is kept for a day, and the requests to the instance are spaced a second apart.
  - query: `lat*`, `lon*`
  - returns: 200 `{area}`, an `Area` with its `ancestors`, or `null` when none is known or the
    lookup is off (`NOMINATIM_URL=off`)
  - errors: 400 `invalid_coordinates`; 502 `locate_unavailable` (the instance did not answer)
- **GET** `/areas/geocode` — *Any baseline role*. Looks for places by name (a town, a valley, a
  peak) to find them on a map, asking the same Nominatim instance as `/areas/locate`: at most 6,
  best first. The answers are kept for a day by the text asked, the requests to the instance are
  spaced a second apart, and only the text goes out.
  - query: `q` (at most 200 characters; blank finds nothing)
  - returns: 200 `[{name, lat, lon, bounds}]`, `bounds` being `{south, west, north, east}` or
    `null`; an empty list when nothing is found or the lookup is off (`NOMINATIM_URL=off`)
  - errors: 400 `area_text_too_long`; 502 `search_unavailable` (the instance did not answer)
- **GET** `/areas/{id}` — *Any baseline role*. One zone with its `ancestors`, the country first.
  - returns: 200 `Area`
  - errors: 400 `invalid_id`; 404 `not_found`
- **POST** `/areas` — *Any baseline role; admin to add a country or a zone in Spain*. Adds a zone
  below another or, without `parent_id` (or with 0), a country: a zone in no other one, a "País"
  unless a `kind` says otherwise. A zone in Spain, at any depth, is only added by an admin: they
  come from the INE's lists.
  - body: `parent_id`, `name*` (at most 200 characters; unique below the same zone ignoring case,
    accents and punctuation), `kind` (at most 60 characters). Without a `kind` it is the kind of the
    zones already below that one; with none below it yet, it has to be given.
  - returns: 201 `Area`
  - errors: 400 `invalid_body`, `unknown_area`, `area_name_required`, `area_kind_required`,
    `area_text_too_long`; 403 `area_root_admin_only`, `area_spain_admin_only`; 409 `duplicate_area`
- **PUT** `/areas/{id}` — *Admin*. Renames a zone, if a `kind` is given changes it (a country can be
  renamed) and, if `parent_id` is in the body, moves it with all that is below it below another zone
  (`null` makes it a country); without `parent_id` it stays where it is.
  - body: `name*`, `kind`, `parent_id`
  - returns: 200 `Area`
  - errors: 400 `invalid_id`, `invalid_body`, `unknown_area`, `area_name_required`,
    `area_text_too_long`; 404 `not_found`; 409 `duplicate_area` (the name is taken where it goes),
    `area_move_cycle` (into itself or into a zone below it)
- **DELETE** `/areas/{id}` — *Admin*. Deletes a zone with no zones below it and no places in it.
  - returns: 204
  - errors: 400 `invalid_id`; 404 `not_found`; 409 `area_has_children`, `area_in_use`
- **POST** `/areas/{id}/merge` — *Admin*. Moves the zones below this one and the places in it to
  another zone below the same one (two countries count as below the same one), and deletes this
  one. If the zone that stays has no official code and this one has, it takes it.
  - body: `into_id*`
  - returns: 200 `{id}`: the zone it was merged into
  - errors: 400 `invalid_id`, `invalid_body`, `area_merge_self`; 404 `not_found`; 409
    `area_merge_parents` (they are not below the same zone), `duplicate_area` (a
    zone below this one has the name of one below the other)

## Distributions

A distribution is something the club hands out to its members (shirts, lottery...). Statuses:
`draft`, `open`, `closed`, `done`. Paying and taking off a payment require saying in which `asset`
account it was made (`account_id`) and record a transaction in the distribution's account.

**Visibility.** A distribution's `visibility` says who can see it, and so do anything about it:
`all` (the default, as it always was), `material` (material, board and admin), `board` (board and
admin) or `admin`. For anybody below that level every route about the distribution — the list, the
distribution, its units, orders, payments, numbers — answers as if it did not exist (404
`not_found`). A draft is only for admin and board whatever its `visibility` says. Only admin sets or
changes it.

- **GET** `/distributions` — *Any baseline role*. Distributions, with `eligible` for the caller. A
  draft is only seen by admin and board, and one whose `visibility` is above the caller's role is
  left out (see below).
  - returns: 200 `[Distribution]`
- **POST** `/distributions` — *Admin or board*. Creates a distribution, as a draft.
  - body: `name*`, `description`, `audience`, `visibility`, `closes_at`, `cutoff_date`,
    `account_id`, `price`, `extra_price`, `max_extra`, `options`, `articles`, `status`
  - returns: 201 `Distribution`
  - errors: 400 `invalid_name`, `invalid_visibility`, `invalid_audience`, `cutoff_required`,
    `invalid_date`, `invalid_price`, `invalid_max_extra`, `invalid_options`, `invalid_articles`,
    `articles_conflict`; 403 `forbidden` (board setting a `visibility` other than `all`)
- **GET** `/distributions/{id}` — *Any baseline role*. One distribution (a draft is 404 for everyone
  but admin and board, and so is one the caller's role is below its `visibility`).
  - returns: 200 `Distribution`
- **PUT** `/distributions/{id}` — *Admin or board*. Replaces all the fields (`options`,
  `articles`, `status` and `visibility` are left as they are when not sent); it also serves to
  change the status one step (or two, between `draft` and `closed`, in a distribution with nothing
  for the members to ask: for all members, no options and no extras). Only admin changes
  `visibility` (403 `forbidden` for board; sending back the current one is fine).
  - body: `name*`, `description`, `audience`, `visibility`, `closes_at`, `cutoff_date`,
    `account_id`, `price`, `extra_price`, `max_extra`, `options`, `articles`, `status`
  - returns: 200 `Distribution`
  - errors: 400 `invalid_status`; 409 `invalid_status_transition`, `has_units`
- **DELETE** `/distributions/{id}` — *Admin*. Deletes the distribution with its orders, unless one
  of them is paid or collected.
  - returns: 204
  - errors: 409 `has_settled_units`
- **GET** `/distributions/{id}/people` — *`for=order`: any baseline role; `for=pickup`: admin, board
  or material*. Members that the ordering and collection selectors offer.
  - query: `for`
  - returns: 200 `[{login, first_name, last_name}]`
- **GET** `/distributions/{id}/units` — *Admin, board or material see all; everyone else their own*.
  Orders of the distribution.
  - returns: 200 `[DistributionUnit]`
- **POST** `/distributions/{id}/units` — *Any baseline role*. Orders a unit (or a quantity of an
  article), for oneself or for another member. Members only while the distribution is open and
  before its deadline; admin, board and material at any time but in a draft.
  - body: `beneficiary_login`, `is_extra`, `article_id`, `quantity`, `choices`
  - returns: 201 `DistributionUnit`
  - errors: 400 `invalid_choices`, `article_required`, `unknown_article`, `invalid_quantity`; 409
    `not_open`, `not_eligible`, `already_registered`, `extras_not_allowed`, `too_many_extras`,
    `article_exhausted`, `article_person_limit`
- **PATCH** `/distributions/{id}/units/{unitID}` — *The person it is for, whoever entered it, admin,
  board or material*. Changes the choices (`choices`, replacing them all) or the quantity
  (`quantity`, in an article's row); one of the two has to be sent.
  - body: `choices`, `quantity`
  - returns: 200 `DistributionUnit`
  - errors: 400 `invalid_choices`, `invalid_quantity`, `missing_fields`; 409 `not_open`,
    `unit_locked`, `quantity_below_paid`, `article_exhausted`, `article_person_limit`
- **DELETE** `/distributions/{id}/units/{unitID}` — *The person it is for, whoever entered it,
  admin, board or material*. Removes an order (not the automatic one of a distribution for
  everybody, nor one with something paid).
  - returns: 204
  - errors: 409 `not_open`, `unit_locked`, `automatic_unit`, `unit_paid`
- **GET** `/distributions/{id}/order` — *Admin, board or material*. What has to be ordered: units
  summed by combination of options.
  - returns: 200 `DistributionOrder`
- **GET** `/distributions/{id}/articles/{articleID}/numbers` — *Admin, board or material*. All the
  numbers of an article and who has each one.
  - returns: 200 `JSON`
  - errors: 400 `article_not_numbered`, `unknown_article`
- **PUT** `/distributions/{id}/units/{unitID}/identifiers` — *Admin, board or material*. Replaces
  the numbers of an order.
  - body: `identifiers`
  - returns: 200 `DistributionUnit`
  - errors: 400 `invalid_identifiers`; 409 `not_deliverable`, `identifier_taken`
- **POST** `/distributions/{id}/units/{unitID}/identifiers` — *Admin, board or material*. Adds
  numbers to an order.
  - body: `identifiers`
  - returns: 200 `DistributionUnit`
  - errors: 400 `invalid_identifiers`; 409 `not_deliverable`, `identifier_taken`
- **DELETE** `/distributions/{id}/units/{unitID}/identifiers` — *Admin, board or material*. Removes
  numbers from an order.
  - query: `identifiers`*
  - returns: 200 `DistributionUnit`
  - errors: 400 `invalid_identifiers`; 409 `not_deliverable`
- **POST** `/distributions/{id}/units/{unitID}/identifiers/assign` — *Admin, board or material*.
  Gives an order the next free numbers.
  - returns: 200 `DistributionUnit`
  - errors: 400 `article_not_numbered`; 409 `not_deliverable`, `not_enough_numbers`,
    `identifier_taken`
- **POST** `/distributions/{id}/pickups` — *Admin, board or material*. Records collections, in a
  batch and all or nothing.
  - body: `unit_ids`, `deliveries`, `picked_up_by_login*`, `assign_numbers`
  - returns: 204
  - errors: 400 `no_units`; 409 `not_deliverable`, `invalid_collector`, `already_picked_up`,
    `identifiers_missing`
- **DELETE** `/distributions/{id}/units/{unitID}/pickup` — *Admin, board or material*. Undoes a
  collection.
  - query: `quantity`, `identifiers`
  - returns: 204
- **POST** `/distributions/{id}/units/{unitID}/return` — *Admin, board or material*. Returns
  collected units: they leave the order and their numbers become free.
  - body: `quantity`, `identifiers`
  - returns: 204
  - errors: 400 `invalid_quantity`, `invalid_identifiers`; 409 `not_deliverable`,
    `quantity_below_paid`
- **POST** `/distributions/{id}/payments` — *Admin or board*. Marks payments, in a batch and all or
  nothing, and records them in Accounting.
  - body: `account_id`, `unit_ids`, `payments`
  - returns: 204
  - errors: 400 `no_units`, `account_required`, `unknown_account`, `account_not_asset`; 409
    `already_paid`, `no_distribution_account`, `account_has_children`
- **POST** `/distributions/{id}/sales` — *Admin or board*. A sale over the counter, for a
  distribution with articles that is no longer a draft: enters the order of the person, gives it
  its numbers, collects the money and hands it over, in one go. Only whoever may have the
  distribution can be sold to (`not_eligible`); numbers asked for by name come first and the rest
  are the next free ones. If a step fails, what the sale already did is undone. When the person
  already had a row of the article, only what the sale adds is paid and handed out.
  - body: `beneficiary_login*`, `article_id*`, `quantity*`, `identifiers`, `paid`, `account_id`
    (required when `paid` and the article costs something), `delivered`
  - returns: 201 `DistributionUnit`
  - errors: 400 `account_required`, `unknown_account`, `invalid_identifiers`, `account_not_asset`,
    `invalid_quantity`, `article_required`; 404 `not_found`; 409 `not_eligible`, `not_deliverable`,
    `article_exhausted`, `not_enough_numbers`, `identifier_taken`, `identifiers_missing`,
    `article_person_limit`
- **POST** `/distributions/{id}/units/{unitID}/payment/reversal` — *Admin or board*. Takes off a
  payment: nothing is deleted, the reverse is recorded (a payment of the other sign in the log of
  payments and a reverse transaction in the accounting).
  - body: `account_id`, `quantity`, `identifiers`
  - returns: 204
  - errors: 400 `account_required`, `unknown_account`, `account_not_asset`, `invalid_quantity`,
    `identifier_not_assigned`; 409 `no_distribution_account`, `identifier_not_paid`

## Document archive and per-person files

Directory trees on disk, read-only: none of this is in the database.

- **GET** `/archive` — *Any baseline role*. Lists a directory of the club's archive (`?path=`), in
  the order of its optional `.order.json` when it has one, else alphabetically.
  - query: `path`
  - returns: 200 `ArchiveListing`
  - errors: 400 `invalid_path`, `not_a_directory`; 503 `archive_unavailable` (the root directory of
    the archive is gone: a problem of the server, not of the path)
- **GET** `/archive/file/{path}` — *Any baseline role*. Content of a document. It also accepts the
  session cookie, for ordinary browser links.
  - query: `download`
  - errors: 400 `invalid_path`, `not_a_file`; 503 `archive_unavailable`
- **GET** `/users/{login}/files` — *The person themselves, admin or board*. Lists a directory of a
  person's files.
  - query: `path`
  - returns: 200 `UserFileListing`
  - errors: 400 `invalid_path`, `not_a_directory`
- **GET** `/users/{login}/files/file/{path}` — *The person themselves, admin or board*. Content of a
  person's file (also with the session cookie).
  - query: `download`
  - errors: 400 `invalid_path`, `not_a_file`

## Accounting

Chart of accounts as a tree and double-entry transactions. Reading for any baseline role; writing
for admin or the optional `money` role. `GET /transactions` and an account's ledger are paged with
`limit` (50 by default, at most 100) and `offset`, and narrowed with `from` and `to` (inclusive
days, `YYYY-MM-DD`) and `q` (words that must all be in the description, in any order and ignoring
case and accents).

- **GET** `/accounts` — *Any baseline role*. Chart of accounts in tree order, with `balance` and
  `last_transaction_at` (in a group, those of its descendants).
  - returns: 200 `[Account]`
- **POST** `/accounts` — *Admin or money*. Creates an account.
  - body: `name*`, `code`, `parent_id`, `type`, `allows_dues`, `allows_licenses`,
    `distribution_default`, `material_rental`, `material_sale`, `federation_fees`, `hidden`. At most
    one account is `federation_fees` (where the payments to the federation for licenses are
    recorded; it has to be `expense`). At most one account is
    `distribution_default`, one `material_rental` (where the rentals of material are recorded) and
    one `material_sale`: marking one takes the mark off the other. They have to be `income`
  - returns: 201 `Account`
  - errors: 400 `invalid_body`, `missing_fields`, `invalid_type`, `unknown_parent_account`; 409
    `duplicate_code`, `parent_has_entries`, `not_income_for_distributions`,
    `not_income_for_material`, `not_expense_for_federation`
- **GET** `/accounts/{id}` — *Any baseline role*. One account.
  - returns: 200 `Account`
  - errors: 400 `invalid_id`
- **PUT** `/accounts/{id}` — *Admin or money*. Corrects name, code, parent account, type and
  flags. Replaces all the fields.
  - body: `name*`, `code`, `parent_id`, `type`, `allows_dues`, `allows_licenses`,
    `distribution_default`, `material_rental`, `material_sale`, `federation_fees`, `hidden`
  - returns: 200 `Account`
  - errors: 400 `invalid_id`, `missing_fields`, `unknown_parent_account`; 409 `duplicate_code`,
    `not_income_for_distributions`, `not_income_for_material`, `not_expense_for_federation`,
    `circular_parent`,
    `parent_has_entries`
- **DELETE** `/accounts/{id}` — *Admin or money*. Deletes an account with no children and no
  entries.
  - returns: 204
  - errors: 400 `invalid_id`; 409 `account_in_use`
- **POST** `/accounts/{id}/move` — *Admin or money*. Swaps the order with the previous (`up`) or
  next (`down`) sibling. Returns the whole chart.
  - body: `direction*`
  - returns: 200 `[Account]`
  - errors: 400 `invalid_id`, `invalid_direction`
- **GET** `/accounts/{id}/transactions` — *Any baseline role*. Ledger of the account, with running
  balance. For an account that groups others, the entries of all its descendants.
  - query: `limit`, `offset`, `from`, `to`, `q`
  - returns: 200 `[AccountEntry]`
  - errors: 400 `invalid_id`, `invalid_date`, `invalid_date_range`
- **GET** `/transactions` — *Any baseline role*. Transactions, most recent first.
  - query: `limit`, `offset`, `from`, `to`, `q`
  - returns: 200 `[Transaction]`
  - errors: 400 `invalid_date`, `invalid_date_range`
- **POST** `/transactions` — *Admin or money*. Records a transaction: two or more entries that sum
  to zero.
  - body: `description*`, `occurred_at*`, `entries*`
  - returns: 201 `Transaction`
  - errors: 400 `invalid_body`, `missing_fields`, `too_few_entries`, `invalid_amount`,
    `duplicate_account`, `unknown_account`; 409 `unbalanced`, `account_has_children`
- **GET** `/transactions/{id}` — *Any baseline role*. One transaction; admin and board also see the
  dues and licenses it paid.
  - returns: 200 `JSON`
  - errors: 400 `invalid_id`
- **PUT** `/transactions/{id}` — *Admin or money*. Replaces description, date and entries.
  - body: `description*`, `occurred_at*`, `entries*`
  - returns: 200 `Transaction`
  - errors: 400 `invalid_id`, `missing_fields`, `too_few_entries`, `invalid_amount`,
    `duplicate_account`, `unknown_account`; 409 `unbalanced`, `account_has_children`
- **DELETE** `/transactions/{id}` — *Admin or money*. Deletes the transaction; if it was the payment
  of a distribution, it undoes it.
  - returns: 204
  - errors: 400 `invalid_id`; 409 `transaction_has_licenses`,
    `transaction_has_distribution_payments`, `transaction_has_files` (remove its files first),
    `transaction_has_material_movement` (a sale or rental of material recorded it: delete the
    movement, which deletes it)

### Files attached to transactions

Documents (tickets, invoices) attached to a transaction, up to 10 MiB each, stored on disk
(`TRANSACTION_FILES_ROOT`). Everybody who can sign in sees that a transaction has files
(`file_count` in `Transaction` and in `AccountEntry`); reading them is for admin, board and money;
attaching and removing, for admin and money.

- **GET** `/transactions/{id}/files` — *Admin, board or money*. The files of a transaction.
  - returns: 200 `[TransactionFile]`
  - errors: 400 `invalid_id`; 404 `transaction_not_found`
- **POST** `/transactions/{id}/files` — *Admin or money*. Attaches one file (`multipart/form-data`,
  field `file`). The type is decided from the file's bytes: a PDF or an image can be shown, anything
  else is only downloaded.
  - returns: 201 `TransactionFile`
  - errors: 400 `invalid_id`, `invalid_body`, `file_required` (missing or empty); 404
    `transaction_not_found`; 413 `file_too_large`
- **GET** `/transactions/{id}/files/{fileId}/file` — *Admin, board or money*; the session cookie is
  accepted too, so a link opens it. The bytes: `inline` for a PDF or an image (`?download=1`
  forces a download), a download for anything else.
  - errors: 400 `invalid_id`; 404 `not_found` (also if it belongs to another transaction)
- **DELETE** `/transactions/{id}/files/{fileId}` — *Admin or money*.
  - returns: 204; errors: 400 `invalid_id`; 404 `not_found`
- **GET** `/transaction-files` — *Admin, board or money*. Every file with the details of its
  transaction (description, date, amount, entries with account names), the transaction most recent
  first.
  - query: `year` (1900–2200), `limit` (1–200, default 50), `offset`
  - returns: 200 `[TransactionFileListing]`
  - errors: 400 `invalid_year`, `invalid_limit`, `invalid_offset`

## Budgets

The budget of a calendar year (1 January to 31 December): an `income` part and an `expenses` part,
each made of line items ("partidas") with an estimated amount, each item standing for one or more
accounts. Everybody who can sign in reads them, with what was really received or spent; only admin
and money change them. The year in the path is 1900 to 2200 (400 `invalid_year` otherwise).

- **GET** `/budgets` — *Any baseline role*. The years that have a budget, newest first, with their
  totals.
  - returns: 200 `[BudgetSummary]`
- **GET** `/budgets/{year}` — *Any baseline role*. The line items with what each one reached (an
  income account counts what came in, an expense account what went out, by the date of the
  transaction) and the totals of both parts. `unassigned_accounts` lists the accounts the saved
  budget does not cover (created after it) with what they moved.
  - returns: 200 `Budget`
  - errors: 400 `invalid_year`; 404 `not_found` (the year has no budget)
- **PUT** `/budgets/{year}` — *Admin or money*. Creates the budget of the year or replaces it whole.
  - body: `income*`, `expenses*`, each a list of `{name*, amount*, account_ids*}`
  - returns: 200 `Budget`
  - errors: 400 `invalid_body`, `invalid_year`, `invalid_item` (blank name, negative amount or more
    than two decimals), `duplicate_item` (a name twice in a part), `item_without_accounts`,
    `unknown_account`, `account_not_budgetable` (a group), `account_type_mismatch` (not income in
    `income`, not expense in `expenses`), `duplicate_account`; 409 `accounts_missing` (an account
    of the ledger that is not hidden is in no item; the message names them), `unbalanced` (the two
    parts do not add up to the same; the message carries both totals)
- **DELETE** `/budgets/{year}` — *Admin or money*.
  - returns: 204; errors: 400 `invalid_year`; 404 `not_found`

## Objects

Fields of the objects the API returns or receives (`*` = required when sending it; a field without a
mark may be missing or null). The detail of each one is in `components.schemas` of the OpenAPI.

### `Error`

| Field | Type |
|---|---|
| `error` | object |

Nested fields:

- `error`: `{code, message}`

### `AdminStatus`

| Field | Type |
|---|---|
| `app` | object |
| `database` | object |
| `mail` | object |
| `telegram` | object |
| `settings` | object |
| `storage` | [object] |
| `disks` | [object] |
| `problems` | [text] |
| `activity` | object |

Nested fields:

- `app`: `{version, vcs_revision, vcs_time, vcs_modified, go_version, started_at}`
- `database`: `{ok, latency_ms, error, migration_version}`
- `mail`: `{smtp_configured}`
- `telegram`: `{log_channel_configured, bot_running, bot_username}`
- `settings`: `{public_base_url, session_ttl_seconds, local_session_ttl_seconds,
  magic_link_ttl_seconds, magic_link_cooldown_seconds, impersonation_ttl_seconds,
  bot_dm_link_ttl_seconds}`
- `storage`: `[{name, path, exists}]`
- `disks`: `[{paths, total_bytes, free_bytes, used_percent}]`, one per filesystem that holds some of
  the storage directories
- `osm`: the mirror of OpenStreetMap (`docs/osm-integration.md`): `{elements, max_age_days,
  sources}`, `elements` those the mirror holds that are in OpenStreetMap as far as the last load
  knows and `max_age_days` how old the data may be before it is a problem (0: not checked). Each
  source (one of the extracts it is loaded from, `spain`, `canary-islands`) is `{source, elements,
  gone, last_run_at, last_run_status, last_error, last_ok_at, data_timestamp, data_age_days, added,
  changed, deleted, unchanged, unknown_zones, unknown_zone_codes, stale, failing}`: the elements it
  holds and those that are no longer in OpenStreetMap, the latest load whatever came of it (when,
  `ok`, `failed` or `running`, and the error), and the latest load that went well (when it ended,
  the date of its data, how old that is, and what it did, and how many municipal boundaries it found
  that the club has no zone for, with the first of their INE codes: the list of municipalities is
  behind, which is not a problem); `stale` says the data is older than the limit and `failing` that
  the latest load failed. `sources` is empty if the mirror was never loaded; `osm` is left out if it
  cannot be read
- `activity`: `{users, requests}`, each `{last_hour, last_day, last_month}`; left out if it cannot
  be read. `users` counts the different people with a session used in the period (a session counts
  in the period of its last use only; an administrator acting as somebody else does not count) and
  `requests` those the API answered under `/api/`, the health check apart, whatever the answer,
  from the counts it keeps per minute (what is still in memory is stored before they are read)
- `problems` is a list of sentences in Spanish saying what is wrong (database not answering, a
  missing directory, a disk at `DISK_ALERT_PERCENT` or more, a load of the OpenStreetMap mirror that
  failed, data of the mirror older than `OSM_MIRROR_MAX_AGE_DAYS`); empty when all is well

### `Token`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `created_at` | datetime |
| `expires_at` | datetime |
| `revoked_at` | datetime |
| `last_used_at` | datetime |
| `last_used_ip` | text |
| `last_used_user_agent` | text |
| `browser` | text |
| `os` | text |
| `current` | boolean |
| `impersonated_by_login` | text |

### `AdminActivity`

| Field | Type |
|---|---|
| `from` | date |
| `to` | date |
| `days` | [object] |

Nested fields:

- `days`: `[{date, users}]`, only days with activity, oldest first; `users` is `[{login, requests}]`
  ordered by login

### `Role`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `description` | text |
| `is_system` | boolean |
| `is_automatic` | boolean |

### `User`

| Field | Type |
|---|---|
| `login` | text |
| `first_name` | text |
| `last_name` | text |
| `national_id` | text |
| `birth_date` | date |
| `gender` | Gender |
| `email` | text |
| `phone` | text |
| `address` | text |
| `postal_code` | text |
| `city` | text |
| `province` | text |
| `emergency_contact` | text |
| `roles` | [text] |
| `last_login_at` | datetime |
| `last_login_ip` | text |
| `membership_number` | integer |
| `membership_start_date` | date |
| `membership_end_date` | date |
| `on_leave` | boolean |
| `last_due_year` | integer |
| `last_due_paid_at` | datetime |
| `license_type` | text |
| `license_year` | integer |
| `license_processed_on` | date |
| `created_at` | datetime |

### `MemberListing`

| Field | Type |
|---|---|
| `login` | text |
| `first_name` | text |
| `last_name` | text |
| `gender` | Gender |
| `age_category` | youth/child/junior/senior/veteran_a/veteran_b |
| `membership_number` | integer |
| `membership_start_date` | date |
| `membership_end_date` | date |
| `on_leave` | boolean |
| `license_type` | text |
| `license_year` | integer |
| `last_due_year` | integer |

### `DirectoryEntry`

| Field | Type |
|---|---|
| `login` | text |
| `first_name` | text |
| `last_name` | text |
| `member` | boolean |
| `former_member` | boolean |

### `CreateUserInput`

| Field | Type |
|---|---|
| `login` | text |
| `first_name*` | text |
| `last_name*` | text |
| `email` | text |
| `national_id` | text |
| `birth_date*` | date |
| `gender` | object |
| `phone` | text |
| `address` | text |
| `postal_code` | text |
| `city` | text |
| `province` | text |
| `emergency_contact` | text |
| `role_names` | [text] |

### `UpdateUserInput`

| Field | Type |
|---|---|
| `login` | text |
| `first_name` | text |
| `last_name` | text |
| `email` | text |
| `national_id` | text |
| `birth_date` | date |
| `gender` | object |
| `phone` | text |
| `address` | text |
| `postal_code` | text |
| `city` | text |
| `province` | text |
| `emergency_contact` | text |

### `Membership`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `first_name` | text |
| `last_name` | text |
| `start_date` | date |
| `end_date` | date |
| `end_reason` | text |

### `Leave`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `start_date` | date |
| `end_date` | date |
| `reason` | text |

### `Due`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `year` | integer |
| `transaction_id` | integer (absent for a due that cost nothing) |
| `created_at` | datetime |
| `paid_at` | datetime |

### `DueFee`

| Field | Type |
|---|---|
| `id` | integer |
| `min_age` | integer |
| `max_age` | integer (`null`: and over) |
| `amount` | number |

### `PersonDueFee`

| Field | Type |
|---|---|
| `year` | integer |
| `age` | integer |
| `amount` | number (`null` if no band covers the age) |

### `YearDues`

| Field | Type |
|---|---|
| `years` | `[integer]` |
| `members` | `[string]` (logins of who was a member at some moment of the year) |
| `on_leave` | `[string]` (of those, who is on temporary leave every day of the year) |
| `paid` | `[Due]` |
| `unpaid` | `[{ user_login, amount }]` (`amount`: what the due costs for the person, `null` if no band) |

### `LicenseType`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `is_other` | boolean |
| `can_process` | boolean |
| `min_age` | integer |
| `max_age` | integer |
| `prices` | `[{year, price}]` (the years in which it was set; it holds until the next one) |
| `extendable_from` | `[integer]` |

### `License`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `license_type_id` | integer |
| `type` | text |
| `other_detail` | text |
| `year` | integer |
| `valid_until` | date |
| `transaction_id` | integer |
| `created_at` | datetime |
| `price` | number |
| `paid` | boolean |
| `paid_on` | datetime |
| `club_processed` | boolean (the club processes the type: only those are paid and delivered) |
| `processed_on` | date (for a type the club does not process, the day it was obtained) |
| `delivered_on` | date |
| `extends_license_id` | integer |

### `BoardMember`

| Field | Type |
|---|---|
| `id` | integer |
| `user_login` | text |
| `first_name` | text |
| `last_name` | text |
| `email` | text |
| `phone` | text |
| `position` | BoardPosition |
| `start_date` | date |
| `end_date` | date |

### `Activity`

| Field | Type |
|---|---|
| `id` | integer |
| `title` | text |
| `type` | caving/canyoning/training/social/other |
| `start_date` | date |
| `end_date` | date |
| `description` | text |
| `cancelled` | boolean |
| `leader_login` | text |
| `visibility` | public/private |
| `max_participants` | integer |

### `CreateActivityInput`

| Field | Type |
|---|---|
| `title*` | text |
| `type` | caving/canyoning/training/social/other |
| `start_date*` | date |
| `end_date*` | date |
| `description` | text |
| `visibility` | public/private |
| `participant_logins` | [text] |
| `leader_login` | text |
| `max_participants` | integer |

### `UpdateActivityInput`

| Field | Type |
|---|---|
| `title` | text |
| `type` | caving/canyoning/training/social/other |
| `start_date` | date |
| `end_date` | date |
| `description` | text |
| `cancelled` | boolean |
| `visibility` | public/private |
| `leader_login` | text |
| `max_participants` | integer or null |

### `Participant`

| Field | Type |
|---|---|
| `activity_id` | integer |
| `user_login` | text |
| `federated` | boolean |
| `added_by_login` | text |
| `added_at` | datetime |

### `Guest`

| Field | Type |
|---|---|
| `id` | integer |
| `activity_id` | integer |
| `name` | text |
| `invited_by_login` | text |
| `added_by_login` | text |
| `added_at` | datetime |

### `Distribution`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `description` | text |
| `audience` | all_members/signup |
| `visibility` | all/material/board/admin |
| `status` | draft/open/closed/done |
| `closes_at` | datetime |
| `cutoff_date` | date |
| `account_id` | integer |
| `account_name` | text |
| `price` | number |
| `extra_price` | number |
| `max_extra` | integer |
| `options` | [object] |
| `articles` | [object] |
| `created_by_login` | text |
| `created_at` | datetime |
| `unit_count` | integer |
| `picked_up_count` | integer |
| `eligible` | boolean |

Nested fields:

- `options`: `[{name, values}]`
- `articles`: `[{id, name, price, max_total, max_per_person, has_identifiers, identifier_fields,
  identifier_total, identifiers_assigned, requested}]`

### `DistributionInput`

| Field | Type |
|---|---|
| `name*` | text |
| `description` | text |
| `audience` | all_members/signup |
| `closes_at` | datetime |
| `cutoff_date` | date |
| `account_id` | integer |
| `price` | number |
| `extra_price` | number |
| `max_extra` | integer |
| `options` | [object] |
| `articles` | [object] |
| `status` | draft/open/closed/done |

Nested fields:

- `options`: `[{name, values}]`
- `articles`: `[{name, price, max_total, max_per_person, has_identifiers, identifier_fields}]`

### `IdentifierField`

| Field | Type |
|---|---|
| `name*` | text |
| `spec*` | text |

### `DistributionUnit`

| Field | Type |
|---|---|
| `id` | integer |
| `distribution_id` | integer |
| `beneficiary_login` | text |
| `beneficiary_name` | text |
| `registered_by_login` | text |
| `registered_at` | datetime |
| `is_extra` | boolean |
| `article_id` | integer |
| `article_name` | text |
| `identifiers` | [text] |
| `quantity` | integer |
| `paid_quantity` | integer |
| `choices` | object |
| `price` | number |
| `paid_at` | datetime |
| `paid_marked_by_login` | text |
| `picked_up_quantity` | integer |
| `delivered_identifiers` | [text] |
| `paid_identifiers` | [text] |
| `picked_up_at` | datetime |
| `pickup_recorded_by_login` | text |
| `picked_up_by_login` | text |

### `DistributionEvent`

| Field | Type |
|---|---|
| `kind` | text |
| `occurred_at` | datetime |
| `unit_id` | integer |
| `beneficiary_login` | text |
| `beneficiary_name` | text |
| `recorded_by_login` | text |
| `recorded_by_name` | text |
| `description` | text |
| `quantity` | integer |
| `identifiers` | [text] |
| `choices` | object |
| `amount` | number |
| `total_after` | number |
| `transaction_id` | integer |
| `picked_up_by_login` | text |
| `picked_up_by_name` | text |

### `DistributionOrder`

| Field | Type |
|---|---|
| `lines` | [object] |
| `total_units` | integer |
| `total_amount` | number |
| `provisional` | boolean |

Nested fields:

- `lines`: `[{article_id, article_name, choices, count}]`

### `ClubInfoItem`

| Field | Type |
|---|---|
| `id` | integer |
| `position` | integer |
| `label` | text |
| `value` | text |
| `copy_value` | text |
| `copy_label` | text |

`copy_value` is the text a button next to the value copies, and `copy_label` the button's text
(it needs a `copy_value`); both are left out when the item has no button.

### `Holiday`

| Field | Type |
|---|---|
| `id` | integer |
| `date` | date |
| `name` | text |

### `ActivityResource`

| Field | Type |
|---|---|
| `id` | integer |
| `activity_id` | integer |
| `type` | text/file |
| `author_login` | text |
| `title` | text |
| `description` | text |
| `file_name` | text |
| `file_size` | integer |
| `content_type` | text |
| `place_id` | integer, absent if the entry is about no place |
| `place_name` | text, with `place_id` |
| `position` | integer |
| `created_at` | datetime |

### `MaterialType`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `kind` | rope/bag/general |
| `position` | integer |
| `description_required` | boolean |
| `attributes` | `[MaterialAttribute]` |

`description_required` says whether the items of the type must have a description; it only
matters for general types (the description of a rope or a bag is always optional). `attributes`
come in the order of the values in an item's name, and are always empty for Cuerda and Saca.

### `MaterialAttribute`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `data_type` | text/enum |
| `required` | boolean |
| `position` | integer |
| `options` | `[MaterialAttributeOption]` |

`options` are the accepted values of an `enum` attribute, by label, and `null` for a `text` one.

### `MaterialAttributeOption`

| Field | Type |
|---|---|
| `id` | integer |
| `label` | text |

### `ItemAttributeValue`

| Field | Type |
|---|---|
| `attribute_id` | integer |
| `name` | text |
| `option_id` | integer |
| `value` | text |

In a request, `attribute_id` plus `option_id` (enum) or `value` (text). In a response, `name` too,
and `value` is always the text to show (the option's label, for an enum).

### `Item`

| Field | Type |
|---|---|
| `id` | integer |
| `kind` | rope/bag/general |
| `type_id` | integer |
| `type_name` | text |
| `brand` | text |
| `model` | text |
| `code` | text |
| `description` | text |
| `attributes` | `[ItemAttributeValue]` |
| `display_name` | text |
| `incomplete` | boolean |
| `total_quantity` | integer |
| `available_quantity` | integer |
| `outstanding_loan_quantity` | integer |
| `status` | available/on_loan/rented/sold/lost/abandoned/maintenance/retired |
| `loanable` | boolean |
| `rentable` | boolean |
| `sellable` | boolean |
| `rental_price_per_week` | number |
| `sale_price` | number |
| `color` | text |
| `rope_type` | caving/canyoning |
| `diameter_mm` | number |
| `manufacture_year` | integer |
| `length_m` | integer |
| `bag_type` | caving/canyoning/quick/special |
| `capacity_liters` | number |

`color` is only there for a rope or a bag that has one, and is the last part of its `display_name`.

### `CreateItemInput`

| Field | Type |
|---|---|
| `type_id*` | integer |
| `brand` | text |
| `model` | text |
| `code` | text |
| `description` | text |
| `attributes` | `[ItemAttributeValue]` |
| `acquired_at` | date |
| `total_quantity` | integer |
| `loanable` | boolean |
| `rental_price_per_week` | number |
| `sale_price` | number |
| `color` | text |
| `rope_type` | caving/canyoning |
| `diameter_mm` | number |
| `manufacture_year` | integer |
| `length_m` | integer |
| `bag_type` | caving/canyoning/quick/special |
| `capacity_liters` | number |

### `Movement`

| Field | Type |
|---|---|
| `id` | integer |
| `item_id` | integer |
| `user_login` | text |
| `type` | loan/rental/sale/acquisition/loss/abandonment/retirement/return |
| `quantity` | integer |
| `transacted_at` | date |
| `returned_at` | date |
| `price` | number |
| `status` | active/completed/overdue/cancelled |
| `recorded_by_login` | text |
| `activity_id` | integer |
| `notes` | text |
| `transaction_id` | integer |

### `LibraryType`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `item_count` | integer |

### `LibraryItem`

| Field | Type |
|---|---|
| `id` | integer |
| `type_id` | integer |
| `type` | text |
| `title` | text |
| `author` | text |
| `publisher` | text |
| `year` | integer |
| `isbn` | text |
| `location` | text |
| `description` | text |
| `acquired_on` | date |
| `ended_on` | date |
| `end_reason` | lost/withdrawn/sold |
| `created_at` | datetime |
| `available` | boolean |
| `has_cover` | boolean |
| `comment_count` | integer |
| `resource_count` | integer |

An item says whether it is `available` (in the library and not out on loan) but never who has it.
`ended_on` and `end_reason` are there together when it has left the library for good.
`resource_count` does not count the cover.

### `LibraryComment`

| Field | Type |
|---|---|
| `id` | integer |
| `item_id` | integer |
| `user_login` | text |
| `body` | text |
| `created_at` | datetime |

### `LibraryResource`

| Field | Type |
|---|---|
| `id` | integer |
| `item_id` | integer |
| `is_cover` | boolean |
| `title` | text |
| `file_name` | text |
| `content_type` | text |
| `file_size` | integer |
| `uploaded_by` | text |
| `created_at` | datetime |

### `LibraryLoan`

| Field | Type |
|---|---|
| `id` | integer |
| `item_id` | integer |
| `item_title` | text |
| `user_login` | text |
| `lent_at` | date |
| `returned_at` | date |
| `recorded_by_login` | text |
| `notes` | text |
| `created_at` | datetime |

`returned_at` is absent while the item is out.

### `Area`

| Field | Type |
|---|---|
| `id` | integer |
| `parent_id` | integer |
| `kind` | text |
| `name` | text |
| `code` | text |
| `created_by` | text |
| `child_count` | integer |
| `place_count` | integer |
| `ancestors` | `[AreaRef]` |

`parent_id` is absent for a country. `code` is an official code when there is one: ISO 3166-1
alpha-2 for a country, the INE's for a Spanish community, province or municipality. `created_by` is
the login of whoever added the zone (`POST /areas`); it is absent for the zones that were loaded
with the catalogue. `child_count` and `place_count` are the zones and the places directly below and
in the zone, not in all its descendants. `ancestors`, the country first and without the zone itself,
are given by a search and by `GET /areas/{id}`, not by the list of the zones below one.

### `AreaRef`

| Field | Type |
|---|---|
| `id` | integer |
| `kind` | text |
| `name` | text |

### `PlaceType`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `kind` | cave/canyon/general |
| `has_state` | boolean |
| `place_count` | integer |

### `PlaceSubtype`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `place_count` | integer |

### `PlaceGeology`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `place_count` | integer |

### `VisitedPlace`

| Field | Type |
|---|---|
| `id` | integer |
| `type_name` | text, what it is: the subtype of a cavity, else its type |
| `name` | text |
| `where` | text, as in `Place` |
| `visits` | integer, in how many activities (started, not cancelled) the person took part and that went there |
| `last_visit` | date, the end date of the latest of them |

### `PlaceListItem`

| Field | Type |
|---|---|
| `id` | integer |
| `type_id` | integer |
| `type_name` | text |
| `kind` | cave/canyon/general |
| `name` | text |
| `alt_names` | `[text]`, empty if there are none |
| `state` | open/permit_required/tourist/closed, absent if the type has none |
| `subtype_id` | integer, only a cavity |
| `subtype` | text, with `subtype_id` |
| `system_id` | integer, only a cavity in a system |
| `system` | text, with `system_id` |
| `area_id` | integer |
| `area_ids` | `[integer]` |
| `where` | text |
| `area_names` | text |
| `lat` | number |
| `lon` | number |
| `altitude_m` | integer |
| `depth_m` | integer |
| `horizontal_length_m` | integer |
| `geology_id` | integer |
| `geology` | text |
| `activity_count` | integer, in how many activities that are not cancelled the place is one of the places they go to |
| `osm_changed` | true if the OpenStreetMap element the place is has changed since it was linked or last reviewed; left out otherwise |
| `visibility` | `PlaceVisibility` |
| `withheld` | `[text]`, the parts that were left out for this viewer; left out when none (always, for now) |

### `PlaceVisibility`

How open a place is, in three levels, each `club` (the members of the club alone) or `public`:

| Field | Type |
|---|---|
| `place` | `club`/`public`: the place itself, with its name, type, state, zone and measures |
| `location` | `club`/`public`: the main coordinate, the other points and how to get there |
| `content` | `club`/`public`: the description, the technical sheet and the files |
| `protected` | boolean: locks the place closed, nothing of it may be public |

Where `place` is closed, whoever may not see it does not know it exists: it is not in the lists and
reading it is a 404. `location` and `content` cannot be more open than `place`; a protected place has
all three at `club`. Who wrote it and the activities that went there are never public. Only the
members of the club reach the routes today, so for them `withheld` is never there and the three
levels only say what an opening would show; the parts are `place`, `measures`, `coordinates`,
`points`, `access`, `sheet`, `files`, `authors` and `activities`.

### `Place`

Everything of a `PlaceListItem`, and:

| Field | Type |
|---|---|
| `access` | text |
| `description` | text |
| `technical_sheet` | text |
| `osm_type` | node/way/relation, left out if the place is not an element of OpenStreetMap |
| `osm_id` | integer, with `osm_type` |
| `osm_changes` | `[OsmChange]`: what is different in the element now from when the place was linked or last reviewed; left out if nothing |
| `area_path` | `[AreaRef]` |
| `created_by` | text (login) |
| `created_at` | datetime |
| `updated_by` | text (login) |
| `updated_at` | datetime |
| `points` | `[PlacePoint]` |
| `file_count` | number |

`area_id` is the most specific zone it is in; `area_ids` are that zone and the ones it is in, the
country first, so that a list can be filtered by any of them; `where` says them from the most
specific one to the country, without the autonomous community when there is a province, since in
Spain the province says it already ("Valdemanco, Madrid, España"); `area_names` are the names of all
of them, the community too ("Valdemanco, Madrid, Comunidad de Madrid, España"), for a search to look
in; `area_path` is the same as references, the country first and with each `kind`. `kind` says what
the place may have: `depth_m`, `horizontal_length_m` and `geology_id` (with its name in `geology`)
only when it is `cave`, `technical_sheet` when it is `cave` or `canyon`. `altitude_m`, optional, is
that of the main coordinate (the other points have their own). `updated_by` and `updated_at` are the
last change of the place, of any of its points or of its files (the same as the creation until there
is one).

### `ActivityPlace`

| Field | Type |
|---|---|
| `id` | number |
| `name` | text |
| `type_name` | text |
| `where` | text: the zone and the ones it is in, from the most specific to the country |

The activities keep only the id of each place; the catalogue says the rest.

### `SystemListItem`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `places` | `[SystemPlaceRef]` |

### `SystemPlaceRef`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `subtype` | text |

### `System`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `description` | text |
| `created_by`, `updated_by` | text (login); the last change of the system, its cavities or its files |
| `created_at`, `updated_at` | datetime |
| `file_count` | integer |
| `places` | `[PlaceListItem]` with `access`, `description`, `technical_sheet`, `files` (its own `[PlaceFile]`, not the system's) and `points` (`[PlacePoint]`) |

### `PlaceFile`

| Field | Type |
|---|---|
| `id` | number |
| `place_id` | number, for a file of a place |
| `system_id` | number, for a file of a system |
| `title` | text, absent if it has no caption |
| `file_name` | text |
| `content_type` | text |
| `file_size` | number (bytes) |
| `uploaded_by` | text (login) |
| `created_at` | datetime |

### `PlacePoint`

| Field | Type |
|---|---|
| `id` | integer |
| `place_id` | integer |
| `kind` | parking/approach/waypoint/access/other |
| `name` | text |
| `lat` | number |
| `lon` | number |
| `altitude_m` | integer |
| `note` | text |
| `created_at` | datetime |

### `OsmPoint`

What a map needs to draw an element of the mirror.

| Field | Type |
|---|---|
| `type` | node/way/relation |
| `id` | integer (unique only among those of its type) |
| `lat` | number (the node itself, or a point inside the shape of a way or a relation) |
| `lon` | number |
| `category` | cave/canyon/mine/hut/via_ferrata |
| `name` | text, left out if the element has none |
| `where` | text, "municipality, province" ("Rasines, Cantabria"); only a search (`/osm/search`) gives it, and it is left out if the element is in no known municipality |

### `OsmChange`

| Field | Type |
|---|---|
| `key` | text: the OpenStreetMap tag (`name`, `name:es`, `alt_name`, `ele`, `description`, `website`, `access`, `fee`, `capacity`, `beds`, `operator`, `max:abseil`, `rating`, `depth`, `length`, or what says what the element is), or `position` (the point moved more than 10 m), or `removed` (the element is no longer in OpenStreetMap) |
| `before` | text, left out if the tag was not there |
| `after` | text, left out if the tag is not there any more |

### `OsmCandidate`

An `OsmPoint` and:

| Field | Type |
|---|---|
| `where` | text, the municipality and the province of the element ("Rasines, Cantabria"); left out if it is in no known zone |
| `distance_m` | integer, metres from the point asked for |
| `name_match` | exact/similar, left out if the name does not look like the one asked |

### `OsmElement`

| Field | Type |
|---|---|
| `type`, `id`, `lat`, `lon`, `category` | as in `OsmPoint` |
| `version` | integer, of the element in OpenStreetMap |
| `timestamp` | datetime, when it was last edited there |
| `tags` | object of text, all the tags as they are |
| `geometry` | GeoJSON of its outline (a polygon, a line or a `MultiLineString` for a canyon), null for a node |
| `deleted_at` | datetime, when it stopped being in OpenStreetMap; null if it is |
| `area_id` | integer, the zone of `areas` the element is in; left out if it is in none known |
| `where` | text, "municipality, province", left out if the element is in no known municipality |

### `ArchiveEntry`

| Field | Type |
|---|---|
| `name` | text |
| `type` | dir/file |
| `size` | integer |
| `modified_at` | datetime |

### `ArchiveListing`

| Field | Type |
|---|---|
| `path` | text |
| `entries` | [ArchiveEntry] |

### `UserFileEntry`

| Field | Type |
|---|---|
| `name` | text |
| `type` | dir/file |
| `size` | integer |
| `modified_at` | datetime |

### `UserFileListing`

| Field | Type |
|---|---|
| `path` | text |
| `entries` | [UserFileEntry] |

### `Account`

| Field | Type |
|---|---|
| `id` | integer |
| `name` | text |
| `code` | text |
| `parent_id` | integer |
| `type` | asset/income/expense |
| `effective_type` | asset/income/expense |
| `allows_dues` | boolean |
| `allows_licenses` | boolean |
| `distribution_default` | boolean |
| `material_rental` | boolean |
| `material_sale` | boolean |
| `federation_fees` | boolean |
| `hidden` | boolean |
| `balance` | number |
| `last_transaction_at` | datetime |

### `AccountEntry`

| Field | Type |
|---|---|
| `transaction_id` | integer |
| `account_id` | integer |
| `account_name` | text |
| `occurred_at` | datetime |
| `description` | text |
| `amount` | number |
| `balance_after` | number |
| `file_count` | integer |

### `Entry`

| Field | Type |
|---|---|
| `id` | integer |
| `account_id` | integer |
| `amount` | number |

### `EntryInput`

| Field | Type |
|---|---|
| `account_id*` | integer |
| `amount*` | number |

### `Transaction`

| Field | Type |
|---|---|
| `id` | integer |
| `description` | text |
| `occurred_at` | datetime |
| `created_at` | datetime |
| `entries` | [Entry] |
| `file_count` | integer |

### `TransactionFile`

| Field | Type |
|---|---|
| `id` | integer |
| `transaction_id` | integer |
| `file_name` | text |
| `content_type` | text |
| `file_size` | integer |
| `uploaded_by` | text (a login; absent if the person was deleted) |
| `created_at` | datetime |

### `TransactionFileListing`

A `TransactionFile` plus `transaction`: `id`, `description`, `occurred_at`, `amount` (what the
transaction moved) and `entries` (`account_id`, `account_name`, `amount`).

### Enumerations

- **`Gender`**: male / female
- **`BoardPosition`**: president / vice_president / secretary / treasurer / member_at_large

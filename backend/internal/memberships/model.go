// Package memberships tracks membership periods (start/end date) for a
// user, and temporary leaves ("bajas temporales") the person takes
// during them. A user can have more than one period as long as they
// don't overlap; that invariant is enforced by the database, not by
// this package. A leave belongs to the person directly, not to one
// specific period, but must still fall entirely within one of their own
// periods — that invariant isn't something a database constraint can
// express across two tables, so this package enforces it itself; see
// Leave's own doc comment.
package memberships

import "time"

type Membership struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"-"`
	// UserLogin is filled in either by ListActive's JOIN (which spans
	// many different people at once, the same as its FirstName/LastName
	// columns) or, for a query scoped to one already-known
	// /users/{login}, directly by the handler — see
	// licenses.Handler for the same split, including the reverse lookup
	// Update needs since it's addressed by membership id, not a user path.
	UserLogin string     `json:"user_login"`
	FirstName string     `json:"first_name,omitempty"`
	LastName  string     `json:"last_name,omitempty"`
	StartDate time.Time  `json:"start_date"`
	EndDate   *time.Time `json:"end_date,omitempty"`
	EndReason *string    `json:"end_reason,omitempty"`
}

type CreateInput struct {
	UserID    int64
	StartDate time.Time
}

// UpdateInput corrects a membership period's dates. StartDate and EndDate
// always replace whatever was there — there's no ambiguity to resolve
// between "leave the date as is" and "clear it" because the edit form
// always sends both, pre-filled with the current values, back. A nil
// EndDate means the period is open (still active), which also lets an
// admin undo an accidental "dar de baja" by clearing the date they'd set.
type UpdateInput struct {
	StartDate time.Time
	EndDate   *time.Time
	EndReason *string
}

// Leave is a "baja temporal": a bounded window where the person steps
// away for a while without actually leaving the club. It belongs to
// the person directly (UserID), not to one specific membership period
// — that keeps every one of a person's own leaves, across however many
// separate alta/baja spans they've had, a single user_id lookup (no
// join through memberships needed just to answer "is this person
// currently on leave" or "how many leaves has this person had" — see
// Repository.IsOnLeave). It still must fall entirely within one of that
// person's own membership periods, though: that invariant isn't
// something a database constraint can express across two tables, so
// CreateLeave/UpdateLeave check it themselves, by finding which single
// period (if any) covers the given dates — see
// Repository.findContainingMembership (migration
// 00016_membership_leaves_by_user.sql). EndDate can be nil — the same
// "still open" shape a membership period's own EndDate already has —
// for a leave that's still ongoing and doesn't have a known end yet;
// see withinMembershipPeriod for what that means for containment.
type Leave struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"-"`
	// UserLogin is filled in by the handler — see License.UserLogin's own
	// doc comment for the same split (a query already scoped under a
	// known /users/{login} vs. one addressed by the leave's own id,
	// which resolves it via a follow-up LoginForUserID call instead).
	UserLogin string     `json:"user_login"`
	StartDate time.Time  `json:"start_date"`
	EndDate   *time.Time `json:"end_date,omitempty"`
	Reason    *string    `json:"reason,omitempty"`
}

type CreateLeaveInput struct {
	UserID    int64
	StartDate time.Time
	EndDate   *time.Time
	Reason    *string
}

type UpdateLeaveInput struct {
	StartDate time.Time
	EndDate   *time.Time
	Reason    *string
}

// Due is one year's membership fee ("cuota"), always tied to the
// transaction that recorded its payment (migration 00014_membership_
// dues_and_license_payments.sql) — a due with no transaction behind it
// doesn't mean anything yet, so there's no "unpaid due" row to
// represent, unlike a membership period itself. Keyed by (UserID, Year)
// rather than by a specific membership, since a rejoining member's due
// for a given year isn't naturally tied to one particular period, and
// this way a year never needs to be reconciled against period
// boundaries. See Service.RecordDue for how the very first one (the
// matrícula + first year's cuota) also starts the membership itself.
type Due struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"-"`
	// UserLogin is filled in by the handler, the same as License.UserLogin
	// — every route here is scoped under a known /users/{login}.
	UserLogin string `json:"user_login"`
	Year      int    `json:"year"`
	// TransactionID is the transaction that recorded the payment; nil (and omitted) for a due of an
	// age band that costs nothing, which has no payment.
	TransactionID *int64    `json:"transaction_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	// PaidAt is when the payment actually happened — its transaction's
	// occurred_at, which is not CreatedAt (when the due was recorded:
	// an admin can register a past year's due long after paying it).
	// Only populated by ListDuesForUser (GET /users/{login}/dues), which
	// joins the transaction; nil, and omitted from the JSON, everywhere
	// else (CreateDue's own RETURNING has no join), the same
	// "only from the listing" pattern accounting.Account.Balance uses.
	PaidAt *time.Time `json:"paid_at,omitempty"`
}

type CreateDueInput struct {
	UserID        int64
	Year          int
	TransactionID int64
}

// UnpaidDue is a person who owes the due of a year and has not paid it.
type UnpaidDue struct {
	UserLogin string `json:"user_login"`
	// Amount is what the due costs for that person's age, nil if no age band covers it.
	Amount *float64 `json:"amount"`
}

// DueFee is what the annual due costs for the ages from MinAge to MaxAge (nil: and over), counting
// the age somebody turns in the year the due covers.
type DueFee struct {
	ID     int64   `json:"id"`
	MinAge int     `json:"min_age"`
	MaxAge *int    `json:"max_age"`
	Amount float64 `json:"amount"`
}

// DueFeeInput is the data of a band, for creating or replacing one.
type DueFeeInput struct {
	MinAge int
	MaxAge *int
	Amount float64
}

// PersonDueFee is what a person owes for the due of a year: their age that year and the amount of
// the band that covers it (nil if none does).
type PersonDueFee struct {
	Year   int      `json:"year"`
	Age    int      `json:"age"`
	Amount *float64 `json:"amount"`
}

// YearDues is what GET /dues says about one year: the dues paid for it, the people who were members
// at the end of it (or are today, for this year or a later one) and have no due for it, and the
// years that have any due at all, newest first. Members lists the logins of everybody who was a
// member at some moment of the year, whether they have a due or not. OnLeave lists those of them who
// are on temporary leave every day of the year: they do not owe the due (they are not in Unpaid).
type YearDues struct {
	Years   []int       `json:"years"`
	Members []string    `json:"members"`
	OnLeave []string    `json:"on_leave"`
	Paid    []Due       `json:"paid"`
	Unpaid  []UnpaidDue `json:"unpaid"`
}

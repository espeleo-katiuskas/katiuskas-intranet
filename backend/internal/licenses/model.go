// Package licenses tracks federative licenses ("licencias federativas")
// held by a person: a type chosen from a fixed-but-evolving catalog
// (license_types, see migration 00007) together with the year it actually
// covers; its date is the day it was processed (ProcessedOn), the day the
// federation received the request and from which the person is federated. "Otra" is the catalog's
// escape hatch — its IsOther flag is true — and requires OtherDetail to
// say which license it actually is. A license is annual: valid through
// December 31 of Year — its own field, not always the same calendar
// year as it was paid (a license requested in December often covers the
// *following* year — see migration 00014). Only someone who had an
// membership period at some point of Year can be assigned one — not
// necessarily right now, nor on the day it was processed, so a license for a
// year someone was a socio can still be recorded after they've since
// caused baja; see Service.Create. A license may also carry the
// TransactionID of whatever payment recorded it (migrations 00014 and
// 00020) — optional, since one the club didn't collect has none — and
// it's never changed afterward (see UpdateInput's own doc comment).
package licenses

import "time"

// LicenseType is one entry in the license name catalog — kept in the
// database rather than a Go enum, since the list of valid names changes
// over time (a new zone, a new federation) without needing a code
// deploy.
//
// CanProcess says whether the club itself can process ("tramitar") the
// type: it does when the type has a price (Prices) in some year, so it is
// worked out and not stored. The price is set for each calendar year, the
// one of the year the license covers. MinAge and MaxAge, when set, bound the age the
// person reaches in that year (the year minus the year of birth).
// ExtendableFrom lists the types whose license can be extended
// ("ampliación") into this one.
type LicenseType struct {
	ID             int64       `json:"id"`
	Name           string      `json:"name"`
	IsOther        bool        `json:"is_other"`
	CanProcess     bool        `json:"can_process"`
	MinAge         *int        `json:"min_age"`
	MaxAge         *int        `json:"max_age"`
	Prices         []TypePrice `json:"prices"`
	ExtendableFrom []int64     `json:"extendable_from"`
}

// TypePrice is what the club charges for a type in one year.
type TypePrice struct {
	Year  int     `json:"year"`
	Price float64 `json:"price"`
}

// PriceFor returns the price of the type for the year: the one set for that
// year or, if there is none, the latest one set for an earlier year, since a
// price holds until the club changes it. A year before the first price has
// none.
func (t LicenseType) PriceFor(year int) (float64, bool) {
	found, price := false, 0.0
	bestYear := 0
	for _, p := range t.Prices {
		if p.Year <= year && (!found || p.Year > bestYear) {
			found, price, bestYear = true, p.Price, p.Year
		}
	}
	return price, found
}

// UpdateTypeInput replaces what the club decides about a catalog type
// apart from its prices: the ages it is for and which types can be
// extended into it.
type UpdateTypeInput struct {
	MinAge, MaxAge *int
	ExtendableFrom []int64
}

type License struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"-"`
	// UserLogin is filled in by the handler, not this package's queries:
	// every route here is either scoped under a known /users/{login}, or
	// resolves the owner separately after the fact (see
	// Handler.update) — cheaper than joining against users on every
	// query just to expose an identifier the caller already gave us. The
	// one exception is ListByTransaction, which spans several people and
	// so joins users itself.
	UserLogin     string `json:"user_login"`
	LicenseTypeID int64  `json:"license_type_id"`
	// Type is the human-readable label: the catalog name, or
	// "<name>: <other_detail>" when the chosen type is "Otra".
	Type        string  `json:"type"`
	OtherDetail *string `json:"other_detail,omitempty"`
	// Year is the calendar year this license actually covers — its own
	// field rather than derived from a date (see the package doc
	// comment for why). ValidUntil (December 31 of Year) is computed
	// from it, never stored on its own.
	Year       int       `json:"year"`
	ValidUntil time.Time `json:"valid_until"`
	// TransactionID is the payment that recorded this license, nil (and
	// omitted from the JSON) for one the club didn't collect — someone
	// federated elsewhere, say, which is the only way to record that
	// (migration 00020). Never itself corrected by Update; see
	// UpdateInput's own doc comment.
	TransactionID *int64    `json:"transaction_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	// Price is what the club charges for it, frozen when the license is
	// entered from the type's price for its year; nil for one the club did
	// not collect (nothing owed).
	Price *float64 `json:"price"`
	// Paid is having a TransactionID, as for a distribution's payment.
	Paid bool `json:"paid"`
	// PaidOn is the date of the transaction that paid it; nil while unpaid.
	PaidOn *time.Time `json:"paid_on"`
	// ClubProcessed says whether the club processes this license's type (it has a price in some
	// year). Only those are paid and delivered: any other has a single date, ProcessedOn, the day
	// it was obtained, and DeliveredOn stays nil.
	ClubProcessed bool `json:"club_processed"`
	// ProcessedOn is when the club sent the request to the federation (the
	// date of the license), DeliveredOn when it
	// reached the person; nil while it has not happened. A license is
	// never delivered without being processed.
	ProcessedOn *time.Time `json:"processed_on"`
	DeliveredOn *time.Time `json:"delivered_on"`
	// ExtendsLicenseID is the license of the same person and year that
	// this one extends ("ampliación"); nil for a new license.
	ExtendsLicenseID *int64 `json:"extends_license_id"`
}

type CreateInput struct {
	UserID        int64
	LicenseTypeID int64
	// OtherDetail is required when LicenseTypeID refers to the "Otra"
	// entry, and forbidden otherwise — see Service.Create.
	OtherDetail *string
	Year        int
	// TransactionID is optional: see License.TransactionID.
	TransactionID *int64
	// ExtendsLicenseID makes it an extension of that license; see
	// Service.Create for the rules.
	ExtendsLicenseID *int64
	// Price overrides the price the service works out (an extension
	// costs the difference between the two types' prices of the year by
	// default). Only for
	// a type the club processes.
	Price *float64
	// Payment, instead of TransactionID, records the payment in the accounting
	// while the license is created (see Service.Create).
	Payment *RecordPaymentInput
	// ProcessedOn and DeliveredOn record a license that is already
	// processed or delivered when it is entered.
	ProcessedOn *time.Time
	DeliveredOn *time.Time
}

// Filter narrows List. Year 0 means every year. Pending is "", "payment",
// "processing" or "delivery": the licenses that still need that step
// (a license with nothing to pay is never pending payment).
type Filter struct {
	Year    int
	Pending string
}

// UpdateInput corrects a license: every field is always sent together
// as a full replace, mirroring memberships.UpdateInput — there's no
// ambiguity between "leave as is" and "clear it" to resolve. Same
// OtherDetail rule as CreateInput; see Service.Update. There's no
// TransactionID here on purpose — correcting a typo on a license's type,
// date or year is a different action from re-litigating which payment
// it belongs to, the same distinction accounting.UpdateAccountInput (no
// Position field) draws for a different resource.
type UpdateInput struct {
	LicenseTypeID int64
	OtherDetail   *string
	Year          int
}

package licenses

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
)

var (
	// ErrNotActiveMember means the target person was never a socio at any
	// point of the license's year — someone can still be assigned a
	// license for a year they were a socio even after having since caused
	// baja, as long as they belonged to the club for at least a day of it.
	ErrNotActiveMember = errors.New("the person must have been a member at some point of the license's year")
	// ErrOtherDetailRequired means the chosen license type is the
	// catalog's "Otra" escape hatch, which must say which license it is.
	ErrOtherDetailRequired = errors.New(`other_detail is required when the license type is "Otra"`)
	// ErrOtherDetailNotAllowed means other_detail was given for a
	// license type other than "Otra", where it doesn't apply.
	ErrOtherDetailNotAllowed = errors.New(`other_detail is only allowed when the license type is "Otra"`)
	// ErrLicenseInYear means the person already has a license of the club for
	// that year, so another can only be requested as an extension of it.
	ErrLicenseInYear = errors.New("the person already has a license for that year: request an extension of it")
	// ErrInvalidExtension means the license to extend does not exist or is
	// not one of the same person and year.
	ErrInvalidExtension = errors.New("extends_license_id must be a license of the same person and year")
	// ErrExtendedNotProcessed means the license to extend has not been
	// processed yet, so there is nothing to extend.
	ErrExtendedNotProcessed = errors.New("the license to extend has not been processed yet")
	// ErrNotAnExtension means the requested type cannot be an extension of
	// the type of the license to extend.
	ErrNotAnExtension = errors.New("the type cannot be requested as an extension of that license's type")
	// ErrAlreadyExtended means another license already extends that one.
	ErrAlreadyExtended = errors.New("the license has already been extended")
	// ErrPriceNotAllowed means a price was given for a type the club does
	// not process.
	ErrPriceNotAllowed = errors.New("price is only allowed for a type the club processes")
	// ErrInvalidPrice means a negative price.
	ErrInvalidPrice = errors.New("price cannot be negative")
	// ErrNoPriceForYear means the club processes the type but has set no
	// price for the year the license covers.
	ErrNoPriceForYear = errors.New("the type has no price for that year")
	// ErrAgeOutOfRange means the person's age in the license's year is
	// outside the ages the type is for.
	ErrAgeOutOfRange = errors.New("the person's age in the license's year is outside the range of the type")
	// ErrInvalidAgeRange means a negative bound or a minimum above the maximum.
	ErrInvalidAgeRange = errors.New("min_age and max_age must not be negative and min_age must not exceed max_age")
	// ErrDeliveredNotProcessed means a delivery was recorded for a license
	// that is not processed.
	ErrDeliveredNotProcessed = errors.New("a license cannot be delivered before it is processed")
	// ErrNothingToPay means a payment was recorded for a license that has
	// no price, which the club did not collect.
	ErrNothingToPay = errors.New("the license has no price: the club did not collect it")
	// ErrDueNotPaid means the person has no annual due for the license's year, so they are not up
	// to date with their payments and the club does not take a license from them.
	ErrDueNotPaid = errors.New("the person has not paid the annual due of the license's year")
	// ErrOnLeave means the person is on temporary leave every day of the license's year, so the
	// club does not take a license of its own for them.
	ErrOnLeave = errors.New("the person is on temporary leave all year, so the club cannot process a license for them")
	// ErrPaymentRequired means a license of a type the club processes with a price was entered
	// with neither its payment nor the transaction that paid it: the club only takes licenses it
	// has been paid for.
	ErrPaymentRequired = errors.New("a license the club processes is entered with its payment: account_id or transaction_id")
	// ErrNotDeliverable means a delivery was recorded for a license of a type the club does not
	// process: it is only obtained, with a single date.
	ErrNotDeliverable = errors.New("a license of a type the club does not process has no delivery")
	// ErrNotPaid means processing was recorded for a license with a price that is not paid.
	ErrNotPaid = errors.New("a license cannot be processed before it is paid")
	// ErrSelfExtension means a type was made an extension of itself.
	ErrSelfExtension = errors.New("a type cannot be an extension of itself")
)

type Service struct {
	repo        *Repository
	memberships *memberships.Service
}

func NewService(repo *Repository, membershipsService *memberships.Service) *Service {
	return &Service{repo: repo, memberships: membershipsService}
}

func (s *Service) ListTypes(ctx context.Context) ([]LicenseType, error) {
	return s.repo.ListTypes(ctx)
}

// GetType returns one catalog type.
func (s *Service) GetType(ctx context.Context, id int64) (LicenseType, error) {
	return s.repo.GetTypeByID(ctx, id)
}

// SetPrice sets what the club charges for a type in a calendar year, or
// removes it (nil). An extension has to stay dearer than the type it extends.
func (s *Service) SetPrice(ctx context.Context, id int64, year int, price *float64) (LicenseType, error) {
	if price != nil && *price < 0 {
		return LicenseType{}, ErrInvalidPrice
	}
	return s.repo.SetPrice(ctx, id, year, price)
}

// UpdateType changes what the club decides about a catalog type: whether it
// processes it, the ages it is for and which types can be extended into it.
// (Its prices are set apart, by year: SetPrice.)
func (s *Service) UpdateType(ctx context.Context, id int64, in UpdateTypeInput) (LicenseType, error) {
	if (in.MinAge != nil && *in.MinAge < 0) || (in.MaxAge != nil && *in.MaxAge < 0) ||
		(in.MinAge != nil && in.MaxAge != nil && *in.MinAge > *in.MaxAge) {
		return LicenseType{}, ErrInvalidAgeRange
	}
	if slices.Contains(in.ExtendableFrom, id) {
		return LicenseType{}, ErrSelfExtension
	}
	return s.repo.UpdateType(ctx, id, in)
}

// normalizeOtherDetail applies the "Otra" rule shared by Create and
// Update: the catalog's escape-hatch entry requires a detail string,
// every other entry forbids one. Returns the OtherDetail to actually
// persist (always nil for a non-"Otra" type, even if one was given).
func normalizeOtherDetail(licenseType LicenseType, otherDetail *string) (*string, error) {
	hasDetail := otherDetail != nil && *otherDetail != ""
	switch {
	case licenseType.IsOther && !hasDetail:
		return nil, ErrOtherDetailRequired
	case !licenseType.IsOther && hasDetail:
		return nil, ErrOtherDetailNotAllowed
	case !licenseType.IsOther:
		return nil, nil
	default:
		return otherDetail, nil
	}
}

// Create records a license, either one the club will process or one the
// person got elsewhere.
//
// A person has one license per year of those the club processes (their type
// has CanProcess): a second one can only be an extension ("ampliación",
// ExtendsLicenseID) of the license they have, which has to be one of those,
// processed, not extended yet and of a type the new one can extend (see
// LicenseType.ExtendableFrom). Licenses of any other type are not limited:
// there may be any number of them in a year, and none is an extension.
//
// For a type the club processes the license carries the price of the type
// for the license's year (an extension, the difference with the price of the
// type it extends that year; Price overrides it), and is entered paid: the
// input gives either the transaction that paid it or the account the money
// went into (Payment), which records it in the accounting in the same database
// transaction. The person must be up to date with their payments, that is, have
// the annual due of the license's year (ErrDueNotPaid). It is neither processed
// nor delivered unless the input says so, and cannot be processed before it is
// paid (SetProgress). A type with an age
// range only takes a person whose age in the license's year, the year minus
// the year of birth, falls in it. For any other type nothing is owed and
// the license is recorded as already processed on the date given (ProcessedOn, today by default), and it
// has no delivery (ErrNotDeliverable): that one date is all it has.
func (s *Service) Create(ctx context.Context, in CreateInput) (License, error) {
	wasMember, err := s.memberships.WasMemberDuringYear(ctx, in.UserID, in.Year)
	if err != nil {
		return License{}, err
	}
	if !wasMember {
		return License{}, ErrNotActiveMember
	}

	licenseType, err := s.repo.GetTypeByID(ctx, in.LicenseTypeID)
	if err != nil {
		return License{}, err
	}
	otherDetail, err := normalizeOtherDetail(licenseType, in.OtherDetail)
	if err != nil {
		return License{}, err
	}
	in.OtherDetail = otherDetail

	birthYear, err := s.repo.BirthYear(ctx, in.UserID)
	if err != nil {
		return License{}, err
	}
	if age := in.Year - birthYear; (licenseType.MinAge != nil && age < *licenseType.MinAge) ||
		(licenseType.MaxAge != nil && age > *licenseType.MaxAge) {
		return License{}, ErrAgeOutOfRange
	}

	if err := s.checkExtension(ctx, &in, licenseType); err != nil {
		return License{}, err
	}
	if err := applyPriceAndProgress(&in, licenseType, s.baseTypePrice(ctx, in.ExtendsLicenseID, in.Year)); err != nil {
		return License{}, err
	}
	if licenseType.CanProcess {
		if onLeave, err := s.memberships.OnLeaveAllYear(ctx, in.UserID, in.Year); err != nil {
			return License{}, err
		} else if onLeave {
			return License{}, ErrOnLeave
		}
		if err := s.checkUpToDate(ctx, in.UserID, in.Year); err != nil {
			return License{}, err
		}
	}
	priced := licenseType.CanProcess && in.Price != nil && *in.Price > 0
	if in.Payment != nil && !priced {
		return License{}, ErrNothingToPay
	}
	if priced && in.TransactionID == nil && in.Payment == nil {
		return License{}, ErrPaymentRequired
	}
	if in.Payment != nil && in.TransactionID != nil {
		return License{}, ErrPaymentRequired
	}

	// Last, after every check that only needs the request itself: a
	// transaction, if one is given, has to exist and have an entry on an
	// account flagged allows_licenses. Without one there's nothing to
	// check — the license wasn't paid through the club.
	if in.TransactionID != nil {
		if err := s.checkTransaction(ctx, *in.TransactionID); err != nil {
			return License{}, err
		}
	}

	if in.Payment != nil {
		if in.Payment.OccurredOn.IsZero() {
			in.Payment.OccurredOn = time.Now()
		}
		return s.repo.CreateWithPayment(ctx, in)
	}
	return s.repo.Create(ctx, in)
}

// checkUpToDate refuses a person with no annual due for the year, paid or exempt.
func (s *Service) checkUpToDate(ctx context.Context, userID int64, year int) error {
	dues, err := s.memberships.ListDuesForUser(ctx, userID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(dues, func(d memberships.Due) bool { return d.Year == year }) {
		return ErrDueNotPaid
	}
	return nil
}

// checkExtension applies the one-license-per-year rule and, for an
// extension, the rules about what it extends.
func (s *Service) checkExtension(ctx context.Context, in *CreateInput, licenseType LicenseType) error {
	if !licenseType.CanProcess {
		// What the club does not process follows no rule: there may be any
		// number of them, and none is an extension.
		if in.ExtendsLicenseID != nil {
			return ErrNotAnExtension
		}
		return nil
	}
	existing, err := s.repo.ListManagedByUserYear(ctx, in.UserID, in.Year)
	if err != nil {
		return err
	}
	if in.ExtendsLicenseID == nil {
		if len(existing) > 0 {
			return ErrLicenseInYear
		}
		return nil
	}
	base, err := s.repo.GetByID(ctx, *in.ExtendsLicenseID)
	if errors.Is(err, ErrNotFound) {
		return ErrInvalidExtension
	}
	if err != nil {
		return err
	}
	if base.UserID != in.UserID || base.Year != in.Year || !slices.ContainsFunc(existing, func(l License) bool { return l.ID == base.ID }) {
		return ErrInvalidExtension
	}
	if base.ProcessedOn == nil {
		return ErrExtendedNotProcessed
	}
	for _, l := range existing {
		if l.ExtendsLicenseID != nil && *l.ExtendsLicenseID == base.ID {
			return ErrAlreadyExtended
		}
	}
	if !slices.Contains(licenseType.ExtendableFrom, base.LicenseTypeID) {
		return ErrNotAnExtension
	}
	return nil
}

// baseTypePrice is the price, for the year, of the type of the license being
// extended; nil if it is not an extension or that type has none that year.
func (s *Service) baseTypePrice(ctx context.Context, extends *int64, year int) *float64 {
	if extends == nil {
		return nil
	}
	base, err := s.repo.GetByID(ctx, *extends)
	if err != nil {
		return nil
	}
	t, err := s.repo.GetTypeByID(ctx, base.LicenseTypeID)
	if err != nil {
		return nil
	}
	if p, ok := t.PriceFor(year); ok {
		return &p
	}
	return nil
}

// applyPriceAndProgress fills in what Create works out: the price, and the
// processed and delivered dates (see Service.Create).
func applyPriceAndProgress(in *CreateInput, licenseType LicenseType, baseTypePrice *float64) error {
	if in.Price != nil && *in.Price < 0 {
		return ErrInvalidPrice
	}
	if !licenseType.CanProcess {
		if in.Price != nil {
			return ErrPriceNotAllowed
		}
		if in.DeliveredOn != nil {
			return ErrNotDeliverable
		}
		if in.ProcessedOn == nil {
			today := time.Now()
			in.ProcessedOn = &today
		}
	} else if in.Price == nil {
		price, ok := licenseType.PriceFor(in.Year)
		if !ok {
			return ErrNoPriceForYear
		}
		if in.ExtendsLicenseID != nil && baseTypePrice != nil {
			price -= *baseTypePrice
		}
		in.Price = &price
	}
	if in.DeliveredOn != nil && in.ProcessedOn == nil {
		return ErrDeliveredNotProcessed
	}
	return nil
}

func (s *Service) checkTransaction(ctx context.Context, transactionID int64) error {
	exists, allowed, err := s.repo.TransactionAllowsLicenses(ctx, transactionID)
	if err != nil {
		return err
	}
	if !exists {
		return ErrUnknownTransaction
	}
	if !allowed {
		return ErrTransactionNotForLicenses
	}
	return nil
}

// SetProgress records when a license was processed and delivered (nil = not
// yet). It is a full replace of both, so clearing one is sending nil; a
// delivery needs a processing.
func (s *Service) SetProgress(ctx context.Context, id int64, processedOn, deliveredOn *time.Time) (License, error) {
	if deliveredOn != nil && processedOn == nil {
		return License{}, ErrDeliveredNotProcessed
	}
	if processedOn != nil || deliveredOn != nil {
		l, err := s.repo.GetByID(ctx, id)
		if err != nil {
			return License{}, err
		}
		if deliveredOn != nil && !l.ClubProcessed {
			return License{}, ErrNotDeliverable
		}
		if processedOn != nil && l.Price != nil && *l.Price > 0 && !l.Paid {
			return License{}, ErrNotPaid
		}
	}
	return s.repo.SetProgress(ctx, id, processedOn, deliveredOn)
}

// SetPayment records the transaction that paid the license, or, with nil,
// takes the payment back (which is what lets that transaction be deleted).
// A license with no price has nothing to pay.
func (s *Service) SetPayment(ctx context.Context, id int64, transactionID *int64) (License, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return License{}, err
	}
	if transactionID == nil {
		return s.repo.SetTransaction(ctx, id, nil)
	}
	if l.Price == nil {
		return License{}, ErrNothingToPay
	}
	if err := s.checkTransaction(ctx, *transactionID); err != nil {
		return License{}, err
	}
	return s.repo.SetTransaction(ctx, id, transactionID)
}

// RecordPayment records the payment of a license in the accounting, in a transaction of its own
// (see Repository.RecordPayment). The date defaults to today.
func (s *Service) RecordPayment(ctx context.Context, id int64, in RecordPaymentInput) (License, error) {
	if in.OccurredOn.IsZero() {
		in.OccurredOn = time.Now()
	}
	return s.repo.RecordPayment(ctx, id, in)
}

// List returns the licenses of everybody that match the filter, with the
// login of their owner.
func (s *Service) List(ctx context.Context, f Filter) ([]License, error) {
	return s.repo.List(ctx, f)
}

// Update corrects a license's type, other_detail or year. It
// doesn't re-check the person's membership status the way Create does
// — that gate is for assigning a new license, not for fixing a typo on
// one someone already has, even after they've since left the club.
func (s *Service) Update(ctx context.Context, id int64, in UpdateInput) (License, error) {
	licenseType, err := s.repo.GetTypeByID(ctx, in.LicenseTypeID)
	if err != nil {
		return License{}, err
	}
	otherDetail, err := normalizeOtherDetail(licenseType, in.OtherDetail)
	if err != nil {
		return License{}, err
	}
	in.OtherDetail = otherDetail

	return s.repo.Update(ctx, id, in)
}

// Get returns a single license by id — used by Handler's own mutation
// notifications (a before/after diff on Update, naming what's about to
// be removed on Delete), not by any route of its own.
func (s *Service) Get(ctx context.Context, id int64) (License, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}

func (s *Service) ListByUser(ctx context.Context, userID int64) ([]License, error) {
	return s.repo.ListByUser(ctx, userID)
}

// ListByTransaction returns every license recorded against the
// transaction. An unknown transaction id just comes back an empty list,
// the same as one that paid for no licenses.
func (s *Service) ListByTransaction(ctx context.Context, transactionID int64) ([]License, error) {
	return s.repo.ListByTransaction(ctx, transactionID)
}

// CurrentByUser returns the person's license for the current year, nil if
// they have none processed — the last of its extensions if there are any. It
// looks for the year itself rather than taking the latest issued: a
// license for next year bought in December is the latest, but it isn't
// the one that covers today. One still being requested does not count.
func (s *Service) CurrentByUser(ctx context.Context, userID int64) (*License, error) {
	byUser, err := s.repo.ListForYear(ctx, []int64{userID}, time.Now().Year())
	if err != nil {
		return nil, err
	}
	if l, ok := byUser[userID]; ok {
		return &l, nil
	}
	return nil, nil
}

// CurrentByUsers is CurrentByUser for a whole list of people in one query: each
// person's license for the current year, none for who has none.
func (s *Service) CurrentByUsers(ctx context.Context, userIDs []int64) (map[int64]License, error) {
	return s.repo.ListForYear(ctx, userIDs, time.Now().Year())
}

// IsCurrentlyFederated reports whether the person has a license for the
// current year — compared by Year (not ValidUntil's exact instant), so
// someone doesn't read as expired for the rest of December 31st itself.
// Used to gate joining a caving or canyoning activity to "socios
// federados".
func (s *Service) IsCurrentlyFederated(ctx context.Context, userID int64) (bool, error) {
	current, err := s.CurrentByUser(ctx, userID)
	return current != nil, err
}

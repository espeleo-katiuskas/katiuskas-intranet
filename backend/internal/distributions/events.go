package distributions

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// EventKind is what happened: units asked for, paid or handed out.
type EventKind string

const (
	EventOrder    EventKind = "order"
	EventPayment  EventKind = "payment"
	EventDelivery EventKind = "delivery"
)

func (k EventKind) Valid() bool {
	return k == EventOrder || k == EventPayment || k == EventDelivery
}

// Event is one line of the history of a distribution. Quantity is negative for a payment taken off
// and for a delivery undone or units taken back. An order is a row of units as it is now, at the
// time it was asked for. RecordedBy is whoever wrote it down; Beneficiary is whose order it is.
type Event struct {
	Kind             EventKind         `json:"kind"`
	OccurredAt       time.Time         `json:"occurred_at"`
	UnitID           *int64            `json:"unit_id,omitempty"`
	BeneficiaryLogin string            `json:"beneficiary_login"`
	BeneficiaryName  string            `json:"beneficiary_name"`
	RecordedByLogin  string            `json:"recorded_by_login"`
	RecordedByName   string            `json:"recorded_by_name"`
	Description      string            `json:"description"`
	Quantity         int               `json:"quantity"`
	Identifiers      []string          `json:"identifiers"`
	Choices          map[string]string `json:"choices,omitempty"`
	// Amount, TotalAfter and TransactionID are only of payments. TotalAfter is what the
	// distribution had collected up to and including this one, over its whole history.
	// TransactionID is the accounting transaction that recorded it, absent for the payments made
	// before they were recorded there.
	Amount        *float64 `json:"amount,omitempty"`
	TotalAfter    *float64 `json:"total_after,omitempty"`
	TransactionID *int64   `json:"transaction_id,omitempty"`
	// PickedUpByLogin and PickedUpByName are only of deliveries: who got the units.
	PickedUpByLogin *string `json:"picked_up_by_login,omitempty"`
	PickedUpByName  *string `json:"picked_up_by_name,omitempty"`
}

// EventFilter narrows and pages the history of a distribution. Kind empty is every kind;
// WithoutPayments leaves the payments out for who may not see them.
type EventFilter struct {
	DistributionID  int64
	Kind            EventKind
	WithoutPayments bool
	From, To        *time.Time
	Limit, Offset   int
}

// logDelivery writes down that quantity units of the unit were handed out to pickedUpByID
// (positive) or stopped being handed out (negative, with no pickedUpByID).
func logDelivery(ctx context.Context, tx pgx.Tx, unitID int64, quantity int, identifiers []string, byID int64, pickedUpByID *int64) error {
	if identifiers == nil {
		identifiers = []string{}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO distribution_deliveries (distribution_id, unit_id, beneficiary_id, description, quantity, identifiers, recorded_by_id, picked_up_by_id)
		SELECT n.distribution_id, n.id, n.beneficiary_id, COALESCE(a.name, d.name), $2::integer, $3, $4, $5
		FROM distribution_units n
		JOIN distributions d ON d.id = n.distribution_id
		LEFT JOIN distribution_articles a ON a.id = n.article_id
		WHERE n.id = $1
	`, unitID, quantity, identifiers, byID, pickedUpByID)
	return err
}

// ListEvents lists the history of a distribution, newest first. Orders nobody entered (the own unit
// of every member, before anybody chooses on it) are not events.
func (r *Repository) ListEvents(ctx context.Context, f EventFilter) ([]Event, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT e.kind, e.occurred_at, e.unit_id, b.login, b.first_name || ' ' || b.last_name,
		       rb.login, rb.first_name || ' ' || rb.last_name, e.description, e.quantity, e.identifiers,
		       e.choices, e.amount, e.total_after, e.transaction_id,
		       pu.login, pu.first_name || ' ' || pu.last_name
		FROM (
			SELECT 'order' AS kind, 1 AS rank, n.id, n.registered_at AS occurred_at, n.id AS unit_id,
			       n.beneficiary_id, n.registered_by_id AS recorded_by_id, COALESCE(a.name, d.name) AS description,
			       n.quantity, '{}'::text[] AS identifiers, n.choices, NULL::float8 AS amount,
			       NULL::float8 AS total_after, NULL::bigint AS transaction_id, NULL::bigint AS picked_up_by_id
			FROM distribution_units n
			JOIN distributions d ON d.id = n.distribution_id
			LEFT JOIN distribution_articles a ON a.id = n.article_id
			WHERE n.distribution_id = $1 AND n.registered_by_id IS NOT NULL
			UNION ALL
			SELECT 'payment', 2, p.id, p.occurred_at, p.unit_id, p.beneficiary_id, p.recorded_by_id,
			       p.description, p.quantity, p.identifiers, NULL, p.amount::float8,
			       SUM(p.amount) OVER (ORDER BY p.occurred_at, p.id)::float8, p.transaction_id, NULL
			FROM distribution_payments p
			WHERE p.distribution_id = $1 AND NOT $3::boolean
			UNION ALL
			SELECT 'delivery', 3, v.id, v.occurred_at, v.unit_id, v.beneficiary_id, v.recorded_by_id,
			       v.description, v.quantity, v.identifiers, NULL, NULL, NULL, NULL, v.picked_up_by_id
			FROM distribution_deliveries v
			WHERE v.distribution_id = $1
		) e
		JOIN users b ON b.id = e.beneficiary_id
		JOIN users rb ON rb.id = e.recorded_by_id
		LEFT JOIN users pu ON pu.id = e.picked_up_by_id
		WHERE ($2::text = '' OR e.kind = $2::text)
		  AND ($4::timestamptz IS NULL OR e.occurred_at >= $4::timestamptz)
		  AND ($5::timestamptz IS NULL OR e.occurred_at < $5::timestamptz + interval '1 day')
		ORDER BY e.occurred_at DESC, e.rank DESC, e.id DESC
		LIMIT $6 OFFSET $7
	`, f.DistributionID, string(f.Kind), f.WithoutPayments, f.From, f.To, f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Kind, &e.OccurredAt, &e.UnitID, &e.BeneficiaryLogin, &e.BeneficiaryName,
			&e.RecordedByLogin, &e.RecordedByName, &e.Description, &e.Quantity, &e.Identifiers,
			&e.Choices, &e.Amount, &e.TotalAfter, &e.TransactionID,
			&e.PickedUpByLogin, &e.PickedUpByName); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

package workspace

import (
	"context"

	"github.com/lib/pq"
)

// OwnProjectPayments is only for the authenticated caller's usage history.
// Project-owner reporting must never query this private payment ledger.
func (s *Store) OwnProjectPayments(ctx context.Context, userID int64, usageIDs []int64) (map[int64]ProjectPayment, error) {
	out := make(map[int64]ProjectPayment)
	if len(usageIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id,p.workspace_id,p.project_paid,p.personal_paid,p.unfunded
		FROM usage_logs u JOIN project_request_payments p
			ON p.api_key_id=u.api_key_id AND p.request_id=u.request_id
		WHERE u.user_id=$1 AND p.user_id=$1 AND u.id=ANY($2::bigint[])
	`, userID, pq.Array(usageIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var payment ProjectPayment
		if err := rows.Scan(&id, &payment.WorkspaceID, &payment.ProjectPaid, &payment.PersonalPaid, &payment.Unfunded); err != nil {
			return nil, err
		}
		out[id] = payment
	}
	return out, rows.Err()
}

package checkin

import (
	"context"
	"fmt"
)

const statsSQL = `
	WITH latest AS (
		SELECT DISTINCT ON (check_ins.user_id)
		       check_ins.user_id,
		       check_ins.status
		FROM check_ins
		ORDER BY check_ins.user_id, check_ins.created_at DESC, check_ins.id DESC
	)
	SELECT users.city,
	       COUNT(*) FILTER (WHERE latest.status = $1)::bigint,
	       COUNT(*) FILTER (WHERE latest.status = $2)::bigint
	FROM latest
	JOIN users ON users.id = latest.user_id
	GROUP BY users.city
	ORDER BY users.city ASC`

// Stats returns aggregated statistics of the latest check-in of every user with
// at least one check-in, country-wide and per city.
func (r *Repository) Stats(ctx context.Context) (Stats, error) {
	rows, err := r.pool.Query(ctx, statsSQL,
		string(StatusWearingUnderwear),
		string(StatusNotWearingUnderwear),
	)
	if err != nil {
		return Stats{}, fmt.Errorf("check-in statistics: %w", err)
	}
	defer rows.Close()

	counts := make([]CityCounts, 0)
	for rows.Next() {
		var (
			city                string
			wearing, notWearing int64
		)
		if err := rows.Scan(&city, &wearing, &notWearing); err != nil {
			return Stats{}, fmt.Errorf("scan check-in statistics: %w", err)
		}

		counts = append(counts, CityCounts{
			City:                city,
			WearingUnderwear:    int(wearing),
			NotWearingUnderwear: int(notWearing),
		})
	}
	if err := rows.Err(); err != nil {
		return Stats{}, fmt.Errorf("check-in statistics: %w", err)
	}

	return buildStats(counts), nil
}

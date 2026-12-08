// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import "github.com/jackc/pgx/v5/pgxpool"

// ProductPool shares transactions with device/installation durable truth.
func (r *Repository) ProductPool() *pgxpool.Pool { return r.pool }

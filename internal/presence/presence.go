// SPDX-License-Identifier: AGPL-3.0-only

package presence

import (
	"context"
	"errors"
	"time"
)

var ErrLeaseLost = errors.New("presence lease lost")

type Record struct {
	DeviceID       string
	GatewayID      string
	SessionID      string
	LeaseExpiresAt time.Time
}

type Store interface {
	Acquire(context.Context, string, string, string, time.Time, time.Duration) (Record, error)
	Renew(context.Context, string, string, string, time.Time, time.Duration) (Record, error)
	Release(context.Context, string, string, string) error
	Active(context.Context, string, time.Time) (Record, error)
}

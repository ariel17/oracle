// Package sysclock is the real ports.Clock.
package sysclock

import (
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Clock reads the system clock.
type Clock struct{}

var _ ports.Clock = Clock{}

// Now implements ports.Clock.
func (Clock) Now() time.Time { return time.Now() }

// After implements ports.Clock.
func (Clock) After(d time.Duration) <-chan time.Time { return time.After(d) }

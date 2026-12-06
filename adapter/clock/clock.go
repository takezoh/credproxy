// Package clock adapts the system clock to the port.Clock interface.
package clock

import "time"

// System is the real clock.
type System struct{}

// Now returns time.Now.
func (System) Now() time.Time { return time.Now() }

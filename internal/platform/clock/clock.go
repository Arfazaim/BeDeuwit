// Package clock provides the production wall-clock implementation of service.Clock.
package clock

import "time"

// SystemClock returns the current UTC time from the operating system clock.
type SystemClock struct{}

// NewSystemClock constructs a SystemClock.
func NewSystemClock() SystemClock {
	return SystemClock{}
}

// Now returns the current UTC timestamp.
func (SystemClock) Now() time.Time {
	return time.Now().UTC()
}

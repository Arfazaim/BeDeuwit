package service

import "time"

// Clock abstracts current time retrieval so services remain deterministic in tests.
type Clock interface {
	Now() time.Time
}

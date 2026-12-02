// Package service contains application business logic and consumer-owned interfaces.
package service

import "context"

// TxManager executes fn atomically inside a single database transaction.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

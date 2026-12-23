package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

const (
	defaultTxPageLimit = 50
	maxTxPageLimit     = 100
	maxMerchantRunes   = 200
	maxNoteRunes       = 1000
	maxIdemKeyLen      = 128
	maxSearchQueryLen  = 100
)

var errIdempotencyRace = errors.New("idempotency key concurrent insert race")

// TransactionAccountRepository defines account locking and balance persistence operations needed by TransactionService.
type TransactionAccountRepository interface {
	GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Account, error)
	UpdateBalance(ctx context.Context, id, userID uuid.UUID, balance decimal.Decimal, updatedAt time.Time) (entity.Account, error)
}

// TransactionCategoryLookup defines category lookup needed to validate category ownership and direction.
type TransactionCategoryLookup interface {
	GetByID(ctx context.Context, id uuid.UUID) (entity.Category, error)
}

// TransactionRepository defines persistence operations for transactions and transfers.
type TransactionRepository interface {
	Create(ctx context.Context, tx entity.Transaction) (entity.Transaction, error)
	GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Transaction, error)
	GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Transaction, error)
	GetByIdempotencyKey(ctx context.Context, userID uuid.UUID, key string) (entity.Transaction, error)
	ListByTransferID(ctx context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error)
	ListByTransferIDForUpdate(ctx context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error)
	List(ctx context.Context, userID uuid.UUID, filter entity.TransactionFilter) ([]entity.Transaction, error)
	Update(ctx context.Context, tx entity.Transaction) (entity.Transaction, error)
	SoftDelete(ctx context.Context, id, userID uuid.UUID, deletedAt time.Time) error
}

// ReceiptConfirmationRepository locks and confirms a scanned receipt when creating a transaction.
type ReceiptConfirmationRepository interface {
	GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error)
	UpdateStatus(ctx context.Context, id, userID uuid.UUID, status string) (entity.Receipt, error)
}

// MerchantRuleUpserter updates user merchant->category preferences on confirmed receipts.
type MerchantRuleUpserter interface {
	Upsert(ctx context.Context, id, userID uuid.UUID, pattern string, categoryID uuid.UUID, updatedAt time.Time) (entity.MerchantRule, error)
}

// TransactionServiceDeps groups dependencies for NewTransactionService.
type TransactionServiceDeps struct {
	TxMgr         TxManager
	Accounts      TransactionAccountRepository
	Categories    TransactionCategoryLookup
	Transactions  TransactionRepository
	Receipts      ReceiptConfirmationRepository
	MerchantRules MerchantRuleUpserter
	Clock         Clock
}

// TransactionService implements atomic income/expense recording, transfers, edits, soft-deletes, and cursor listing.
type TransactionService struct {
	txMgr         TxManager
	accounts      TransactionAccountRepository
	categories    TransactionCategoryLookup
	txs           TransactionRepository
	receipts      ReceiptConfirmationRepository
	merchantRules MerchantRuleUpserter
	clock         Clock
}

// NewTransactionService constructs a TransactionService.
func NewTransactionService(deps TransactionServiceDeps) *TransactionService {
	return &TransactionService{
		txMgr:         deps.TxMgr,
		accounts:      deps.Accounts,
		categories:    deps.Categories,
		txs:           deps.Transactions,
		receipts:      deps.Receipts,
		merchantRules: deps.MerchantRules,
		clock:         deps.Clock,
	}
}

// CreateTransactionInput carries fields for POST /api/v1/transactions.
type CreateTransactionInput struct {
	AccountID      uuid.UUID
	CategoryID     *uuid.UUID
	ReceiptID      *uuid.UUID
	Type           string
	Amount         string
	OccurredAt     time.Time
	Merchant       *string
	Note           *string
	Source         string
	IdempotencyKey string
}

// UpdateTransactionInput carries optional patch fields for PATCH /api/v1/transactions/:id.
type UpdateTransactionInput struct {
	AccountID     *uuid.UUID
	CategoryID    *uuid.UUID
	ClearCategory bool
	Type          *string
	Amount        *string
	OccurredAt    *time.Time
	Merchant      *string
	Note          *string
}

// CreateTransferInput carries fields for POST /api/v1/transfers.
type CreateTransferInput struct {
	FromAccountID  uuid.UUID
	ToAccountID    uuid.UUID
	Amount         string
	Fee            *string
	FeeCategoryID  *uuid.UUID
	OccurredAt     time.Time
	Note           *string
	IdempotencyKey string
}

// AdjustBalanceInput carries fields for POST /api/v1/accounts/:id/adjust-balance.
type AdjustBalanceInput struct {
	ActualBalance  string
	CategoryID     *uuid.UUID
	OccurredAt     *time.Time
	Note           *string
	IdempotencyKey string
}

// ListTransactionsInput carries query filters and cursor pagination options for GET /api/v1/transactions.
type ListTransactionsInput struct {
	AccountID  *uuid.UUID
	CategoryID *uuid.UUID
	Type       *string
	From       *time.Time
	To         *time.Time
	Query      string
	Cursor     string
	Limit      int
}

// TransactionPage holds a page of transactions and an optional opaque cursor for the next page.
type TransactionPage struct {
	Items      []entity.Transaction
	NextCursor *string
}

// Create records a new income or expense transaction and updates its account balance atomically.
// When replayed is true, an existing transaction matching IdempotencyKey is returned without side effects.
func (s *TransactionService) Create(ctx context.Context, userID uuid.UUID, in CreateTransactionInput) (entity.Transaction, bool, error) {
	if userID == uuid.Nil {
		return entity.Transaction{}, false, apperror.Unauthenticated("Authentication required")
	}

	txType := strings.ToLower(strings.TrimSpace(in.Type))
	source := strings.ToLower(strings.TrimSpace(in.Source))
	if source == "" {
		source = entity.TransactionSourceManual
	}

	var issues []apperror.FieldIssue
	if in.AccountID == uuid.Nil {
		issues = append(issues, apperror.FieldIssue{Field: "account_id", Issue: "is required"})
	}
	if txType != entity.TransactionTypeIncome && txType != entity.TransactionTypeExpense {
		issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "must be income or expense"})
	}
	amount, amtIssue := parseMoney(in.Amount, false)
	if amtIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "amount", Issue: amtIssue})
	}
	if in.OccurredAt.IsZero() {
		issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "is required"})
	}
	if !isValidTransactionSource(source) {
		issues = append(issues, apperror.FieldIssue{Field: "source", Issue: "must be manual, share, or camera"})
	}
	merchant, merchIssue := normalizeOptionalText(in.Merchant, maxMerchantRunes)
	if merchIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "merchant", Issue: merchIssue})
	}
	note, noteIssue := normalizeOptionalText(in.Note, maxNoteRunes)
	if noteIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "note", Issue: noteIssue})
	}
	idemKey, idemIssue := normalizeIdempotencyKey(in.IdempotencyKey)
	if idemIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "idempotency_key", Issue: idemIssue})
	}
	if len(issues) > 0 {
		return entity.Transaction{}, false, apperror.Validation("Invalid transaction request", issues...)
	}

	if idemKey != nil {
		if existing, found, err := s.lookupNonTransferIdempotency(ctx, userID, *idemKey); err != nil || found {
			return existing, found, err
		}
	}

	if err := s.validateCategoryForDirection(ctx, userID, in.CategoryID, txType); err != nil {
		return entity.Transaction{}, false, err
	}

	now := s.clock.Now().UTC()
	var created entity.Transaction

	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		acc, accErr := s.accounts.GetByIDForUpdate(txCtx, in.AccountID, userID)
		if accErr != nil {
			return mapRepoErr(accErr, "Account not found", "")
		}
		if acc.IsArchived {
			return apperror.Conflict("Cannot record a new transaction on an archived account")
		}

		if in.ReceiptID != nil {
			if err := s.confirmReceiptForTransaction(txCtx, userID, *in.ReceiptID, merchant, in.CategoryID, now); err != nil {
				return err
			}
		}

		txRow, createErr := s.txs.Create(txCtx, entity.Transaction{
			ID:             newID(),
			UserID:         userID,
			AccountID:      acc.ID,
			CategoryID:     in.CategoryID,
			Type:           txType,
			Amount:         amount,
			OccurredAt:     in.OccurredAt.UTC(),
			Merchant:       merchant,
			Note:           note,
			Source:         source,
			ReceiptID:      in.ReceiptID,
			IdempotencyKey: idemKey,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if createErr != nil {
			if idemKey != nil && errors.Is(createErr, entity.ErrConflict) {
				return errIdempotencyRace
			}
			return mapRepoErr(createErr, "Referenced account or category not found", "Duplicate transaction")
		}

		nextBalance := acc.Balance.Add(txRow.SignedEffect())
		if _, balErr := s.accounts.UpdateBalance(txCtx, acc.ID, userID, nextBalance, now); balErr != nil {
			return apperror.Internal(balErr)
		}

		created = txRow
		return nil
	})
	if err != nil {
		if idemKey != nil && errors.Is(err, errIdempotencyRace) {
			return s.lookupNonTransferIdempotency(ctx, userID, *idemKey)
		}
		return entity.Transaction{}, false, err
	}

	return created, false, nil
}

// CreateTransfer moves money between two same-currency accounts owned by userID in one atomic DB transaction.
// When an optional positive fee is provided, an expense transaction linked via transfer_id is recorded on from_account_id.
func (s *TransactionService) CreateTransfer(ctx context.Context, userID uuid.UUID, in CreateTransferInput) (entity.Transfer, bool, error) {
	if userID == uuid.Nil {
		return entity.Transfer{}, false, apperror.Unauthenticated("Authentication required")
	}

	var issues []apperror.FieldIssue
	if in.FromAccountID == uuid.Nil {
		issues = append(issues, apperror.FieldIssue{Field: "from_account_id", Issue: "is required"})
	}
	if in.ToAccountID == uuid.Nil {
		issues = append(issues, apperror.FieldIssue{Field: "to_account_id", Issue: "is required"})
	}
	if in.FromAccountID != uuid.Nil && in.FromAccountID == in.ToAccountID {
		issues = append(issues, apperror.FieldIssue{Field: "to_account_id", Issue: "must be different from from_account_id"})
	}
	amount, amtIssue := parseMoney(in.Amount, false)
	if amtIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "amount", Issue: amtIssue})
	}
	fee := decimal.Zero
	if in.Fee != nil && strings.TrimSpace(*in.Fee) != "" {
		parsedFee, feeIssue := parseMoney(*in.Fee, true)
		if feeIssue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "fee", Issue: feeIssue})
		} else {
			fee = parsedFee
		}
	}
	if in.FeeCategoryID != nil && !fee.IsPositive() {
		issues = append(issues, apperror.FieldIssue{Field: "fee_category_id", Issue: "requires fee greater than 0"})
	}
	if in.OccurredAt.IsZero() {
		issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "is required"})
	}
	note, noteIssue := normalizeOptionalText(in.Note, maxNoteRunes)
	if noteIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "note", Issue: noteIssue})
	}
	idemKey, idemIssue := normalizeIdempotencyKey(in.IdempotencyKey)
	if idemIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "idempotency_key", Issue: idemIssue})
	}
	if len(issues) > 0 {
		return entity.Transfer{}, false, apperror.Validation("Invalid transfer request", issues...)
	}

	if idemKey != nil {
		if existing, found, err := s.lookupTransferIdempotency(ctx, userID, *idemKey); err != nil || found {
			return existing, found, err
		}
	}

	if fee.IsPositive() {
		if err := s.validateCategoryForDirection(ctx, userID, in.FeeCategoryID, entity.TransactionTypeExpense); err != nil {
			return entity.Transfer{}, false, err
		}
	}

	now := s.clock.Now().UTC()
	var result entity.Transfer

	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		fromAcc, toAcc, lockErr := s.lockTwoAccounts(txCtx, userID, in.FromAccountID, in.ToAccountID)
		if lockErr != nil {
			return lockErr
		}
		if fromAcc.IsArchived || toAcc.IsArchived {
			return apperror.Conflict("Cannot transfer using an archived account")
		}
		if fromAcc.Currency != toAcc.Currency {
			return apperror.Validation(
				"Cross-currency transfers are not supported",
				apperror.FieldIssue{Field: "to_account_id", Issue: "currency must match source account"},
			)
		}

		transferID := newID()
		occurredUTC := in.OccurredAt.UTC()

		outLeg, outErr := s.txs.Create(txCtx, entity.Transaction{
			ID:             newID(),
			UserID:         userID,
			AccountID:      fromAcc.ID,
			Type:           entity.TransactionTypeTransferOut,
			Amount:         amount,
			OccurredAt:     occurredUTC,
			Note:           note,
			Source:         entity.TransactionSourceManual,
			TransferID:     &transferID,
			IdempotencyKey: idemKey,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if outErr != nil {
			if idemKey != nil && errors.Is(outErr, entity.ErrConflict) {
				return errIdempotencyRace
			}
			return mapRepoErr(outErr, "Account not found", "Duplicate transfer")
		}

		inLeg, inErr := s.txs.Create(txCtx, entity.Transaction{
			ID:         newID(),
			UserID:     userID,
			AccountID:  toAcc.ID,
			Type:       entity.TransactionTypeTransferIn,
			Amount:     amount,
			OccurredAt: occurredUTC,
			Note:       note,
			Source:     entity.TransactionSourceManual,
			TransferID: &transferID,
			CreatedAt:  now,
			UpdatedAt:  now,
		})
		if inErr != nil {
			return apperror.Internal(inErr)
		}

		var feeLegPtr *entity.Transaction
		totalOut := amount
		if fee.IsPositive() {
			feeNote := "Biaya transfer"
			feeLeg, feeErr := s.txs.Create(txCtx, entity.Transaction{
				ID:         newID(),
				UserID:     userID,
				AccountID:  fromAcc.ID,
				CategoryID: in.FeeCategoryID,
				Type:       entity.TransactionTypeExpense,
				Amount:     fee,
				OccurredAt: occurredUTC,
				Note:       &feeNote,
				Source:     entity.TransactionSourceManual,
				TransferID: &transferID,
				CreatedAt:  now,
				UpdatedAt:  now,
			})
			if feeErr != nil {
				return mapRepoErr(feeErr, "Referenced category not found", "Duplicate transfer fee")
			}
			feeLegPtr = &feeLeg
			totalOut = totalOut.Add(fee)
		}

		if _, err := s.accounts.UpdateBalance(txCtx, fromAcc.ID, userID, fromAcc.Balance.Sub(totalOut), now); err != nil {
			return apperror.Internal(err)
		}
		if _, err := s.accounts.UpdateBalance(txCtx, toAcc.ID, userID, toAcc.Balance.Add(amount), now); err != nil {
			return apperror.Internal(err)
		}

		result = entity.Transfer{
			TransferID: transferID,
			OutLeg:     outLeg,
			InLeg:      inLeg,
			FeeLeg:     feeLegPtr,
		}
		return nil
	})
	if err != nil {
		if idemKey != nil && errors.Is(err, errIdempotencyRace) {
			return s.lookupTransferIdempotency(ctx, userID, *idemKey)
		}
		return entity.Transfer{}, false, err
	}

	return result, false, nil
}

// AdjustBalance creates an atomic income or expense transaction matching the delta between actual_balance and current balance.
func (s *TransactionService) AdjustBalance(ctx context.Context, userID, accountID uuid.UUID, in AdjustBalanceInput) (entity.Transaction, bool, error) {
	if userID == uuid.Nil {
		return entity.Transaction{}, false, apperror.Unauthenticated("Authentication required")
	}

	var issues []apperror.FieldIssue
	if accountID == uuid.Nil {
		issues = append(issues, apperror.FieldIssue{Field: "id", Issue: "must be a valid UUID"})
	}
	actualBalance, balIssue := parseMoney(in.ActualBalance, true)
	if balIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "actual_balance", Issue: balIssue})
	}
	if in.OccurredAt != nil && in.OccurredAt.IsZero() {
		issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "must not be empty"})
	}
	note, noteIssue := normalizeOptionalText(in.Note, maxNoteRunes)
	if noteIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "note", Issue: noteIssue})
	}
	idemKey, idemIssue := normalizeIdempotencyKey(in.IdempotencyKey)
	if idemIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "idempotency_key", Issue: idemIssue})
	}
	if len(issues) > 0 {
		return entity.Transaction{}, false, apperror.Validation("Invalid balance adjustment request", issues...)
	}

	if idemKey != nil {
		if existing, found, err := s.lookupNonTransferIdempotency(ctx, userID, *idemKey); err != nil || found {
			return existing, found, err
		}
	}

	now := s.clock.Now().UTC()
	occurredAt := now
	if in.OccurredAt != nil {
		occurredAt = in.OccurredAt.UTC()
	}
	if note == nil {
		defaultNote := "Penyesuaian saldo"
		note = &defaultNote
	}

	var created entity.Transaction
	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		acc, accErr := s.accounts.GetByIDForUpdate(txCtx, accountID, userID)
		if accErr != nil {
			return mapRepoErr(accErr, "Account not found", "")
		}
		if acc.IsArchived {
			return apperror.Conflict("Cannot adjust balance of an archived account")
		}

		delta := actualBalance.Sub(acc.Balance)
		if delta.IsZero() {
			return apperror.Validation(
				"Invalid balance adjustment request",
				apperror.FieldIssue{Field: "actual_balance", Issue: "must differ from current balance"},
			)
		}

		txType := entity.TransactionTypeExpense
		if delta.IsPositive() {
			txType = entity.TransactionTypeIncome
		}
		if err := s.validateCategoryForDirection(txCtx, userID, in.CategoryID, txType); err != nil {
			return err
		}

		txRow, createErr := s.txs.Create(txCtx, entity.Transaction{
			ID:             newID(),
			UserID:         userID,
			AccountID:      acc.ID,
			CategoryID:     in.CategoryID,
			Type:           txType,
			Amount:         delta.Abs(),
			OccurredAt:     occurredAt,
			Note:           note,
			Source:         entity.TransactionSourceManual,
			IdempotencyKey: idemKey,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if createErr != nil {
			if idemKey != nil && errors.Is(createErr, entity.ErrConflict) {
				return errIdempotencyRace
			}
			return mapRepoErr(createErr, "Referenced account or category not found", "Duplicate adjustment")
		}

		if _, balErr := s.accounts.UpdateBalance(txCtx, acc.ID, userID, actualBalance, now); balErr != nil {
			return apperror.Internal(balErr)
		}

		created = txRow
		return nil
	})
	if err != nil {
		if idemKey != nil && errors.Is(err, errIdempotencyRace) {
			return s.lookupNonTransferIdempotency(ctx, userID, *idemKey)
		}
		return entity.Transaction{}, false, err
	}

	return created, false, nil
}

// GetByID fetches an active transaction owned by userID.
func (s *TransactionService) GetByID(ctx context.Context, userID, txID uuid.UUID) (entity.Transaction, error) {
	if userID == uuid.Nil {
		return entity.Transaction{}, apperror.Unauthenticated("Authentication required")
	}
	tx, err := s.txs.GetByID(ctx, txID, userID)
	if err != nil {
		return entity.Transaction{}, mapRepoErr(err, "Transaction not found", "")
	}
	return tx, nil
}

// List returns a cursor-paginated list of active transactions owned by userID.
func (s *TransactionService) List(ctx context.Context, userID uuid.UUID, in ListTransactionsInput) (TransactionPage, error) {
	if userID == uuid.Nil {
		return TransactionPage{}, apperror.Unauthenticated("Authentication required")
	}

	limit := in.Limit
	if limit == 0 {
		limit = defaultTxPageLimit
	}
	if limit < 1 || limit > maxTxPageLimit {
		return TransactionPage{}, apperror.Validation(
			"Invalid pagination parameter",
			apperror.FieldIssue{Field: "limit", Issue: fmt.Sprintf("must be between 1 and %d", maxTxPageLimit)},
		)
	}

	var typeFilter *string
	if in.Type != nil {
		t := strings.ToLower(strings.TrimSpace(*in.Type))
		if t != "" {
			if !isValidAnyTransactionType(t) {
				return TransactionPage{}, apperror.Validation(
					"Invalid transaction filter",
					apperror.FieldIssue{Field: "type", Issue: "must be income, expense, transfer_in, or transfer_out"},
				)
			}
			typeFilter = &t
		}
	}

	if in.From != nil && in.To != nil && in.From.After(*in.To) {
		return TransactionPage{}, apperror.Validation(
			"Invalid date range",
			apperror.FieldIssue{Field: "from", Issue: "must not be after to"},
		)
	}

	var searchPattern *string
	if q := strings.TrimSpace(in.Query); q != "" {
		if utf8.RuneCountInString(q) > maxSearchQueryLen {
			return TransactionPage{}, apperror.Validation(
				"Invalid search filter",
				apperror.FieldIssue{Field: "q", Issue: fmt.Sprintf("must not exceed %d characters", maxSearchQueryLen)},
			)
		}
		escaped := escapeLikePattern(q)
		pat := "%" + escaped + "%"
		searchPattern = &pat
	}

	var cursorTime *time.Time
	var cursorID *uuid.UUID
	if trimmedCursor := strings.TrimSpace(in.Cursor); trimmedCursor != "" {
		ct, cid, err := decodeTransactionCursor(trimmedCursor)
		if err != nil {
			return TransactionPage{}, apperror.Validation(
				"Invalid pagination cursor",
				apperror.FieldIssue{Field: "cursor", Issue: "must be a valid cursor"},
			)
		}
		cursorTime = &ct
		cursorID = &cid
	}

	rows, err := s.txs.List(ctx, userID, entity.TransactionFilter{
		AccountID:        in.AccountID,
		CategoryID:       in.CategoryID,
		Type:             typeFilter,
		From:             in.From,
		To:               in.To,
		SearchPattern:    searchPattern,
		CursorOccurredAt: cursorTime,
		CursorID:         cursorID,
		Limit:            int32(limit + 1),
	})
	if err != nil {
		return TransactionPage{}, apperror.Internal(err)
	}

	var nextCursor *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		encoded := encodeTransactionCursor(last.OccurredAt, last.ID)
		nextCursor = &encoded
	}

	return TransactionPage{
		Items:      rows,
		NextCursor: nextCursor,
	}, nil
}

// Update modifies a transaction (or both legs of a transfer) and recomputes affected account balances atomically.
func (s *TransactionService) Update(ctx context.Context, userID, txID uuid.UUID, in UpdateTransactionInput) (entity.Transaction, error) {
	if userID == uuid.Nil {
		return entity.Transaction{}, apperror.Unauthenticated("Authentication required")
	}
	if in.AccountID == nil && in.CategoryID == nil && !in.ClearCategory &&
		in.Type == nil && in.Amount == nil && in.OccurredAt == nil &&
		in.Merchant == nil && in.Note == nil {
		return entity.Transaction{}, apperror.Validation("At least one field must be provided for update")
	}

	now := s.clock.Now().UTC()
	var updated entity.Transaction

	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		current, getErr := s.txs.GetByIDForUpdate(txCtx, txID, userID)
		if getErr != nil {
			return mapRepoErr(getErr, "Transaction not found", "")
		}

		if current.TransferID != nil {
			res, trErr := s.updateTransferLegs(txCtx, userID, current, in, now)
			if trErr != nil {
				return trErr
			}
			updated = res
			return nil
		}

		res, regErr := s.updateRegularTransaction(txCtx, userID, current, in, now)
		if regErr != nil {
			return regErr
		}
		updated = res
		return nil
	})
	if err != nil {
		return entity.Transaction{}, err
	}

	return updated, nil
}

// Delete soft-deletes a transaction (or both legs of a transfer) and reverses its balance impact atomically.
func (s *TransactionService) Delete(ctx context.Context, userID, txID uuid.UUID) error {
	if userID == uuid.Nil {
		return apperror.Unauthenticated("Authentication required")
	}

	now := s.clock.Now().UTC()

	return s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		current, err := s.txs.GetByIDForUpdate(txCtx, txID, userID)
		if err != nil {
			return mapRepoErr(err, "Transaction not found", "")
		}

		if current.TransferID != nil {
			legs, legErr := s.txs.ListByTransferIDForUpdate(txCtx, userID, *current.TransferID)
			if legErr != nil {
				return apperror.Internal(legErr)
			}
			outLeg, inLeg, feeLeg, pairErr := splitTransferLegs(legs)
			if pairErr != nil {
				return pairErr
			}

			outAcc, inAcc, lockErr := s.lockTwoAccounts(txCtx, userID, outLeg.AccountID, inLeg.AccountID)
			if lockErr != nil {
				return lockErr
			}

			outRestore := outLeg.Amount
			if feeLeg != nil {
				outRestore = outRestore.Add(feeLeg.Amount)
			}
			if _, err := s.accounts.UpdateBalance(txCtx, outAcc.ID, userID, outAcc.Balance.Add(outRestore), now); err != nil {
				return apperror.Internal(err)
			}
			if _, err := s.accounts.UpdateBalance(txCtx, inAcc.ID, userID, inAcc.Balance.Sub(inLeg.Amount), now); err != nil {
				return apperror.Internal(err)
			}
			if err := s.txs.SoftDelete(txCtx, outLeg.ID, userID, now); err != nil {
				return apperror.Internal(err)
			}
			if err := s.txs.SoftDelete(txCtx, inLeg.ID, userID, now); err != nil {
				return apperror.Internal(err)
			}
			if feeLeg != nil {
				if err := s.txs.SoftDelete(txCtx, feeLeg.ID, userID, now); err != nil {
					return apperror.Internal(err)
				}
			}
			return nil
		}

		acc, accErr := s.accounts.GetByIDForUpdate(txCtx, current.AccountID, userID)
		if accErr != nil {
			return mapRepoErr(accErr, "Account not found", "")
		}

		reversedBalance := acc.Balance.Sub(current.SignedEffect())
		if _, err := s.accounts.UpdateBalance(txCtx, acc.ID, userID, reversedBalance, now); err != nil {
			return apperror.Internal(err)
		}
		if err := s.txs.SoftDelete(txCtx, current.ID, userID, now); err != nil {
			return apperror.Internal(err)
		}
		return nil
	})
}

func (s *TransactionService) updateRegularTransaction(
	ctx context.Context,
	userID uuid.UUID,
	current entity.Transaction,
	in UpdateTransactionInput,
	now time.Time,
) (entity.Transaction, error) {
	next := current
	var issues []apperror.FieldIssue

	if in.AccountID != nil {
		if *in.AccountID == uuid.Nil {
			issues = append(issues, apperror.FieldIssue{Field: "account_id", Issue: "must be a valid UUID"})
		} else {
			next.AccountID = *in.AccountID
		}
	}
	if in.Type != nil {
		t := strings.ToLower(strings.TrimSpace(*in.Type))
		if t != entity.TransactionTypeIncome && t != entity.TransactionTypeExpense {
			issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "must be income or expense"})
		} else {
			next.Type = t
		}
	}
	if in.Amount != nil {
		amt, issue := parseMoney(*in.Amount, false)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "amount", Issue: issue})
		} else {
			next.Amount = amt
		}
	}
	if in.OccurredAt != nil {
		if in.OccurredAt.IsZero() {
			issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "must not be empty"})
		} else {
			next.OccurredAt = in.OccurredAt.UTC()
		}
	}
	if in.ClearCategory {
		next.CategoryID = nil
	} else if in.CategoryID != nil {
		cid := *in.CategoryID
		next.CategoryID = &cid
	}
	if in.Merchant != nil {
		m, issue := normalizeOptionalText(in.Merchant, maxMerchantRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "merchant", Issue: issue})
		} else {
			next.Merchant = m
		}
	}
	if in.Note != nil {
		n, issue := normalizeOptionalText(in.Note, maxNoteRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "note", Issue: issue})
		} else {
			next.Note = n
		}
	}
	if len(issues) > 0 {
		return entity.Transaction{}, apperror.Validation("Invalid transaction update request", issues...)
	}

	if err := s.validateCategoryForDirection(ctx, userID, next.CategoryID, next.Type); err != nil {
		return entity.Transaction{}, err
	}

	oldAcc, newAcc, lockErr := s.lockTwoAccounts(ctx, userID, current.AccountID, next.AccountID)
	if lockErr != nil {
		return entity.Transaction{}, lockErr
	}
	if next.AccountID != current.AccountID && newAcc.IsArchived {
		return entity.Transaction{}, apperror.Conflict("Cannot move transaction to an archived account")
	}

	if oldAcc.ID == newAcc.ID {
		recomputed := oldAcc.Balance.Sub(current.SignedEffect()).Add(next.SignedEffect())
		if !recomputed.Equal(oldAcc.Balance) {
			if _, err := s.accounts.UpdateBalance(ctx, oldAcc.ID, userID, recomputed, now); err != nil {
				return entity.Transaction{}, apperror.Internal(err)
			}
		}
	} else {
		oldBalance := oldAcc.Balance.Sub(current.SignedEffect())
		newBalance := newAcc.Balance.Add(next.SignedEffect())
		if _, err := s.accounts.UpdateBalance(ctx, oldAcc.ID, userID, oldBalance, now); err != nil {
			return entity.Transaction{}, apperror.Internal(err)
		}
		if _, err := s.accounts.UpdateBalance(ctx, newAcc.ID, userID, newBalance, now); err != nil {
			return entity.Transaction{}, apperror.Internal(err)
		}
	}

	next.UpdatedAt = now
	saved, err := s.txs.Update(ctx, next)
	if err != nil {
		return entity.Transaction{}, apperror.Internal(err)
	}
	return saved, nil
}

func (s *TransactionService) updateTransferLegs(
	ctx context.Context,
	userID uuid.UUID,
	target entity.Transaction,
	in UpdateTransactionInput,
	now time.Time,
) (entity.Transaction, error) {
	var issues []apperror.FieldIssue
	if in.AccountID != nil {
		issues = append(issues, apperror.FieldIssue{Field: "account_id", Issue: "cannot be changed on a transfer transaction"})
	}
	if in.Type != nil {
		issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "cannot be changed on a transfer transaction"})
	}

	legs, err := s.txs.ListByTransferIDForUpdate(ctx, userID, *target.TransferID)
	if err != nil {
		return entity.Transaction{}, apperror.Internal(err)
	}
	outLeg, inLeg, feeLeg, pairErr := splitTransferLegs(legs)
	if pairErr != nil {
		return entity.Transaction{}, pairErr
	}

	if feeLeg != nil && target.ID == feeLeg.ID {
		return s.updateTransferFeeLeg(ctx, userID, *feeLeg, in, issues, now)
	}

	if in.CategoryID != nil || in.ClearCategory {
		issues = append(issues, apperror.FieldIssue{Field: "category_id", Issue: "transfers cannot have a category"})
	}

	newAmount := outLeg.Amount
	if in.Amount != nil {
		amt, issue := parseMoney(*in.Amount, false)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "amount", Issue: issue})
		} else {
			newAmount = amt
		}
	}

	newOccurred := outLeg.OccurredAt
	if in.OccurredAt != nil {
		if in.OccurredAt.IsZero() {
			issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "must not be empty"})
		} else {
			newOccurred = in.OccurredAt.UTC()
		}
	}

	newMerchant := outLeg.Merchant
	if in.Merchant != nil {
		m, issue := normalizeOptionalText(in.Merchant, maxMerchantRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "merchant", Issue: issue})
		} else {
			newMerchant = m
		}
	}

	newNote := outLeg.Note
	if in.Note != nil {
		n, issue := normalizeOptionalText(in.Note, maxNoteRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "note", Issue: issue})
		} else {
			newNote = n
		}
	}

	if len(issues) > 0 {
		return entity.Transaction{}, apperror.Validation("Invalid transfer update request", issues...)
	}

	delta := newAmount.Sub(outLeg.Amount)
	if !delta.IsZero() {
		outAcc, inAcc, lockErr := s.lockTwoAccounts(ctx, userID, outLeg.AccountID, inLeg.AccountID)
		if lockErr != nil {
			return entity.Transaction{}, lockErr
		}
		if _, err := s.accounts.UpdateBalance(ctx, outAcc.ID, userID, outAcc.Balance.Sub(delta), now); err != nil {
			return entity.Transaction{}, apperror.Internal(err)
		}
		if _, err := s.accounts.UpdateBalance(ctx, inAcc.ID, userID, inAcc.Balance.Add(delta), now); err != nil {
			return entity.Transaction{}, apperror.Internal(err)
		}
	}

	outLeg.Amount = newAmount
	outLeg.OccurredAt = newOccurred
	outLeg.Merchant = newMerchant
	outLeg.Note = newNote
	outLeg.UpdatedAt = now

	inLeg.Amount = newAmount
	inLeg.OccurredAt = newOccurred
	inLeg.Merchant = newMerchant
	inLeg.Note = newNote
	inLeg.UpdatedAt = now

	savedOut, err := s.txs.Update(ctx, outLeg)
	if err != nil {
		return entity.Transaction{}, apperror.Internal(err)
	}
	savedIn, err := s.txs.Update(ctx, inLeg)
	if err != nil {
		return entity.Transaction{}, apperror.Internal(err)
	}

	if target.ID == savedIn.ID {
		return savedIn, nil
	}
	return savedOut, nil
}

func (s *TransactionService) updateTransferFeeLeg(
	ctx context.Context,
	userID uuid.UUID,
	feeLeg entity.Transaction,
	in UpdateTransactionInput,
	issues []apperror.FieldIssue,
	now time.Time,
) (entity.Transaction, error) {
	next := feeLeg
	if in.Amount != nil {
		amt, issue := parseMoney(*in.Amount, false)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "amount", Issue: issue})
		} else {
			next.Amount = amt
		}
	}
	if in.OccurredAt != nil {
		if in.OccurredAt.IsZero() {
			issues = append(issues, apperror.FieldIssue{Field: "occurred_at", Issue: "must not be empty"})
		} else {
			next.OccurredAt = in.OccurredAt.UTC()
		}
	}
	if in.ClearCategory {
		next.CategoryID = nil
	} else if in.CategoryID != nil {
		cid := *in.CategoryID
		next.CategoryID = &cid
	}
	if in.Merchant != nil {
		m, issue := normalizeOptionalText(in.Merchant, maxMerchantRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "merchant", Issue: issue})
		} else {
			next.Merchant = m
		}
	}
	if in.Note != nil {
		n, issue := normalizeOptionalText(in.Note, maxNoteRunes)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "note", Issue: issue})
		} else {
			next.Note = n
		}
	}
	if len(issues) > 0 {
		return entity.Transaction{}, apperror.Validation("Invalid transfer fee update request", issues...)
	}

	if err := s.validateCategoryForDirection(ctx, userID, next.CategoryID, entity.TransactionTypeExpense); err != nil {
		return entity.Transaction{}, err
	}

	delta := next.Amount.Sub(feeLeg.Amount)
	if !delta.IsZero() {
		acc, lockErr := s.accounts.GetByIDForUpdate(ctx, feeLeg.AccountID, userID)
		if lockErr != nil {
			return entity.Transaction{}, mapRepoErr(lockErr, "Account not found", "")
		}
		if _, err := s.accounts.UpdateBalance(ctx, acc.ID, userID, acc.Balance.Sub(delta), now); err != nil {
			return entity.Transaction{}, apperror.Internal(err)
		}
	}

	next.UpdatedAt = now
	saved, err := s.txs.Update(ctx, next)
	if err != nil {
		return entity.Transaction{}, apperror.Internal(err)
	}
	return saved, nil
}

// lockTwoAccounts acquires FOR UPDATE locks in deterministic UUID byte order to eliminate deadlocks (AGENTS.md §5.6).
func (s *TransactionService) lockTwoAccounts(ctx context.Context, userID, idA, idB uuid.UUID) (entity.Account, entity.Account, error) {
	cmp := bytes.Compare(idA[:], idB[:])
	if cmp == 0 {
		acc, err := s.accounts.GetByIDForUpdate(ctx, idA, userID)
		if err != nil {
			return entity.Account{}, entity.Account{}, mapRepoErr(err, "Account not found", "")
		}
		return acc, acc, nil
	}

	if cmp < 0 {
		accA, err := s.accounts.GetByIDForUpdate(ctx, idA, userID)
		if err != nil {
			return entity.Account{}, entity.Account{}, mapRepoErr(err, "Account not found", "")
		}
		accB, err := s.accounts.GetByIDForUpdate(ctx, idB, userID)
		if err != nil {
			return entity.Account{}, entity.Account{}, mapRepoErr(err, "Account not found", "")
		}
		return accA, accB, nil
	}

	accB, err := s.accounts.GetByIDForUpdate(ctx, idB, userID)
	if err != nil {
		return entity.Account{}, entity.Account{}, mapRepoErr(err, "Account not found", "")
	}
	accA, err := s.accounts.GetByIDForUpdate(ctx, idA, userID)
	if err != nil {
		return entity.Account{}, entity.Account{}, mapRepoErr(err, "Account not found", "")
	}
	return accA, accB, nil
}

func (s *TransactionService) validateCategoryForDirection(ctx context.Context, userID uuid.UUID, categoryID *uuid.UUID, txType string) error {
	if categoryID == nil {
		return nil
	}
	if *categoryID == uuid.Nil {
		return apperror.Validation(
			"Invalid category",
			apperror.FieldIssue{Field: "category_id", Issue: "must be a valid UUID"},
		)
	}
	cat, err := s.categories.GetByID(ctx, *categoryID)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return apperror.NotFound("Category not found")
		}
		return apperror.Internal(err)
	}
	if !cat.IsSystem() && *cat.UserID != userID {
		return apperror.NotFound("Category not found")
	}
	if cat.Type != txType {
		return apperror.Validation(
			"Category type mismatch",
			apperror.FieldIssue{Field: "category_id", Issue: fmt.Sprintf("category must have type %s", txType)},
		)
	}
	return nil
}

func (s *TransactionService) lookupNonTransferIdempotency(ctx context.Context, userID uuid.UUID, key string) (entity.Transaction, bool, error) {
	existing, err := s.txs.GetByIdempotencyKey(ctx, userID, key)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Transaction{}, false, nil
		}
		return entity.Transaction{}, false, apperror.Internal(err)
	}
	if existing.DeletedAt != nil {
		return entity.Transaction{}, false, apperror.Conflict("Transaction with this Idempotency-Key was already deleted")
	}
	if existing.IsTransfer() {
		return entity.Transaction{}, false, apperror.Conflict("Idempotency-Key was already used for a transfer")
	}
	return existing, true, nil
}

func (s *TransactionService) lookupTransferIdempotency(ctx context.Context, userID uuid.UUID, key string) (entity.Transfer, bool, error) {
	existing, err := s.txs.GetByIdempotencyKey(ctx, userID, key)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Transfer{}, false, nil
		}
		return entity.Transfer{}, false, apperror.Internal(err)
	}
	if existing.DeletedAt != nil {
		return entity.Transfer{}, false, apperror.Conflict("Transfer with this Idempotency-Key was already deleted")
	}
	if existing.TransferID == nil {
		return entity.Transfer{}, false, apperror.Conflict("Idempotency-Key was already used for a regular transaction")
	}
	legs, err := s.txs.ListByTransferID(ctx, userID, *existing.TransferID)
	if err != nil {
		return entity.Transfer{}, false, apperror.Internal(err)
	}
	outLeg, inLeg, feeLeg, pairErr := splitTransferLegs(legs)
	if pairErr != nil {
		return entity.Transfer{}, false, pairErr
	}
	return entity.Transfer{
		TransferID: *existing.TransferID,
		OutLeg:     outLeg,
		InLeg:      inLeg,
		FeeLeg:     feeLeg,
	}, true, nil
}

func splitTransferLegs(legs []entity.Transaction) (outLeg, inLeg entity.Transaction, feeLeg *entity.Transaction, err error) {
	if len(legs) < 2 || len(legs) > 3 {
		return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(fmt.Errorf("expected 2 or 3 transfer legs, got %d", len(legs)))
	}
	for _, l := range legs {
		switch l.Type {
		case entity.TransactionTypeTransferOut:
			if outLeg.ID != uuid.Nil {
				return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(errors.New("duplicate transfer_out leg"))
			}
			outLeg = l
		case entity.TransactionTypeTransferIn:
			if inLeg.ID != uuid.Nil {
				return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(errors.New("duplicate transfer_in leg"))
			}
			inLeg = l
		case entity.TransactionTypeExpense:
			if feeLeg != nil {
				return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(errors.New("duplicate transfer fee leg"))
			}
			copied := l
			feeLeg = &copied
		default:
			return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(fmt.Errorf("unexpected transfer leg type %q", l.Type))
		}
	}
	if outLeg.ID == uuid.Nil || inLeg.ID == uuid.Nil {
		return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(errors.New("corrupt transfer legs"))
	}
	if feeLeg != nil && feeLeg.AccountID != outLeg.AccountID {
		return entity.Transaction{}, entity.Transaction{}, nil, apperror.Internal(errors.New("transfer fee leg account mismatch"))
	}
	return outLeg, inLeg, feeLeg, nil
}

func (s *TransactionService) confirmReceiptForTransaction(
	ctx context.Context,
	userID, receiptID uuid.UUID,
	merchant *string,
	categoryID *uuid.UUID,
	now time.Time,
) error {
	if receiptID == uuid.Nil {
		return apperror.Validation("Invalid receipt", apperror.FieldIssue{Field: "receipt_id", Issue: "must be a valid UUID"})
	}
	if s.receipts == nil {
		return apperror.NotFound("Receipt not found")
	}

	rec, err := s.receipts.GetByIDForUpdate(ctx, receiptID, userID)
	if err != nil {
		return mapRepoErr(err, "Receipt not found", "")
	}
	switch rec.Status {
	case entity.ReceiptStatusConfirmed:
		return apperror.Conflict("Receipt has already been confirmed")
	case entity.ReceiptStatusFailed, entity.ReceiptStatusExpired:
		return apperror.Conflict("Receipt cannot be confirmed in its current state")
	}
	if rec.ExpiresAt != nil && !now.Before(*rec.ExpiresAt) {
		return apperror.Conflict("Receipt has expired")
	}

	if _, err := s.receipts.UpdateStatus(ctx, receiptID, userID, entity.ReceiptStatusConfirmed); err != nil {
		return apperror.Internal(err)
	}

	if s.merchantRules != nil && merchant != nil && categoryID != nil {
		if pattern := normalizeMerchantPattern(*merchant); pattern != "" {
			if _, err := s.merchantRules.Upsert(ctx, newID(), userID, pattern, *categoryID, now); err != nil {
				return apperror.Internal(err)
			}
		}
	}
	return nil
}

func encodeTransactionCursor(occurredAt time.Time, id uuid.UUID) string {
	raw := strconv.FormatInt(occurredAt.UTC().UnixNano(), 10) + "|" + id.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeTransactionCursor(cursor string) (time.Time, uuid.UUID, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 2 {
		return time.Time{}, uuid.Nil, errors.New("invalid cursor format")
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(parts[1])
	if err != nil || id == uuid.Nil {
		return time.Time{}, uuid.Nil, errors.New("invalid cursor uuid")
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

func normalizeOptionalText(v *string, maxRunes int) (*string, string) {
	if v == nil {
		return nil, ""
	}
	trimmed := strings.TrimSpace(*v)
	if trimmed == "" {
		return nil, ""
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return nil, fmt.Sprintf("must not exceed %d characters", maxRunes)
	}
	return &trimmed, ""
}

func normalizeIdempotencyKey(raw string) (*string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ""
	}
	if len(trimmed) > maxIdemKeyLen {
		return nil, fmt.Sprintf("must not exceed %d characters", maxIdemKeyLen)
	}
	return &trimmed, ""
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func isValidTransactionSource(s string) bool {
	switch s {
	case entity.TransactionSourceManual, entity.TransactionSourceShare, entity.TransactionSourceCamera:
		return true
	default:
		return false
	}
}

func isValidAnyTransactionType(t string) bool {
	switch t {
	case entity.TransactionTypeIncome,
		entity.TransactionTypeExpense,
		entity.TransactionTypeTransferIn,
		entity.TransactionTypeTransferOut:
		return true
	default:
		return false
	}
}

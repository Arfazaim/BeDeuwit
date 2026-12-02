package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

const maxAccountNameRunes = 100

// AccountRepository defines persistence operations for user accounts.
type AccountRepository interface {
	Create(ctx context.Context, acc entity.Account) (entity.Account, error)
	ListByUser(ctx context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error)
	GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Account, error)
	Update(ctx context.Context, acc entity.Account) (entity.Account, error)
	Archive(ctx context.Context, id, userID uuid.UUID, updatedAt time.Time) (entity.Account, error)
}

// AccountService implements CRUD and archiving rules for financial accounts.
type AccountService struct {
	accounts AccountRepository
	clock    Clock
}

// NewAccountService constructs an AccountService.
func NewAccountService(accounts AccountRepository, clock Clock) *AccountService {
	return &AccountService{
		accounts: accounts,
		clock:    clock,
	}
}

// CreateAccountInput holds input fields for creating a new account.
type CreateAccountInput struct {
	Name           string
	Type           string
	Currency       string
	OpeningBalance string
}

// UpdateAccountInput holds optional fields for patching an existing account.
type UpdateAccountInput struct {
	Name       *string
	Type       *string
	IsArchived *bool
}

// Create validates and creates a new account for userID.
func (s *AccountService) Create(ctx context.Context, userID uuid.UUID, in CreateAccountInput) (entity.Account, error) {
	if userID == uuid.Nil {
		return entity.Account{}, apperror.Unauthenticated("Authentication required")
	}

	name := strings.TrimSpace(in.Name)
	accType := strings.ToLower(strings.TrimSpace(in.Type))
	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = entity.DefaultCurrency
	}

	var issues []apperror.FieldIssue
	if name == "" {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: "is required"})
	} else if utf8.RuneCountInString(name) > maxAccountNameRunes {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxAccountNameRunes)})
	}
	if !isValidAccountType(accType) {
		issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "must be one of bank, ewallet, cash"})
	}
	if !isValidCurrencyCode(currency) {
		issues = append(issues, apperror.FieldIssue{Field: "currency", Issue: "must be a 3-letter uppercase ISO currency code"})
	}

	opening := decimal.Zero
	if strings.TrimSpace(in.OpeningBalance) != "" {
		parsed, issue := parseMoney(in.OpeningBalance, true)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "opening_balance", Issue: issue})
		} else {
			opening = parsed
		}
	}

	if len(issues) > 0 {
		return entity.Account{}, apperror.Validation("Invalid account request", issues...)
	}

	now := s.clock.Now().UTC()
	created, err := s.accounts.Create(ctx, entity.Account{
		ID:             newID(),
		UserID:         userID,
		Name:           name,
		Type:           accType,
		Currency:       currency,
		OpeningBalance: opening,
		Balance:        opening,
		IsArchived:     false,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		return entity.Account{}, mapRepoErr(err, "Account not found", "Account name already exists")
	}
	return created, nil
}

// List returns userID's accounts, excluding archived accounts unless includeArchived is true.
func (s *AccountService) List(ctx context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error) {
	if userID == uuid.Nil {
		return nil, apperror.Unauthenticated("Authentication required")
	}
	list, err := s.accounts.ListByUser(ctx, userID, includeArchived)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	return list, nil
}

// GetByID fetches a single account owned by userID (returns 404 if absent or owned by another user).
func (s *AccountService) GetByID(ctx context.Context, userID, accountID uuid.UUID) (entity.Account, error) {
	if userID == uuid.Nil {
		return entity.Account{}, apperror.Unauthenticated("Authentication required")
	}
	acc, err := s.accounts.GetByID(ctx, accountID, userID)
	if err != nil {
		return entity.Account{}, mapRepoErr(err, "Account not found", "")
	}
	return acc, nil
}

// Update applies partial modifications to an account owned by userID.
func (s *AccountService) Update(ctx context.Context, userID, accountID uuid.UUID, in UpdateAccountInput) (entity.Account, error) {
	if userID == uuid.Nil {
		return entity.Account{}, apperror.Unauthenticated("Authentication required")
	}
	if in.Name == nil && in.Type == nil && in.IsArchived == nil {
		return entity.Account{}, apperror.Validation("At least one field must be provided for update")
	}

	current, err := s.accounts.GetByID(ctx, accountID, userID)
	if err != nil {
		return entity.Account{}, mapRepoErr(err, "Account not found", "")
	}

	var issues []apperror.FieldIssue
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			issues = append(issues, apperror.FieldIssue{Field: "name", Issue: "must not be empty"})
		} else if utf8.RuneCountInString(name) > maxAccountNameRunes {
			issues = append(issues, apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxAccountNameRunes)})
		} else {
			current.Name = name
		}
	}
	if in.Type != nil {
		accType := strings.ToLower(strings.TrimSpace(*in.Type))
		if !isValidAccountType(accType) {
			issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "must be one of bank, ewallet, cash"})
		} else {
			current.Type = accType
		}
	}
	if in.IsArchived != nil {
		current.IsArchived = *in.IsArchived
	}

	if len(issues) > 0 {
		return entity.Account{}, apperror.Validation("Invalid account update request", issues...)
	}

	current.UpdatedAt = s.clock.Now().UTC()
	updated, err := s.accounts.Update(ctx, current)
	if err != nil {
		return entity.Account{}, mapRepoErr(err, "Account not found", "Account name already exists")
	}
	return updated, nil
}

// Archive marks an account owned by userID as archived.
func (s *AccountService) Archive(ctx context.Context, userID, accountID uuid.UUID) (entity.Account, error) {
	if userID == uuid.Nil {
		return entity.Account{}, apperror.Unauthenticated("Authentication required")
	}
	archived, err := s.accounts.Archive(ctx, accountID, userID, s.clock.Now().UTC())
	if err != nil {
		return entity.Account{}, mapRepoErr(err, "Account not found", "")
	}
	return archived, nil
}

func isValidAccountType(t string) bool {
	switch t {
	case entity.AccountTypeBank, entity.AccountTypeEWallet, entity.AccountTypeCash:
		return true
	default:
		return false
	}
}

func isValidCurrencyCode(c string) bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}

func entityErrNotFound() error     { return entity.ErrNotFound }
func entityErrConflict() error     { return entity.ErrConflict }
func notFoundErr(msg string) error { return apperror.NotFound(msg) }
func conflictErr(msg string) error { return apperror.Conflict(msg) }
func internalErr(err error) error  { return apperror.Internal(err) }

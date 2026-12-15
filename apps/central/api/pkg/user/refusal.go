package user

import (
	"errors"

	"github.com/google/uuid"
)

// Refusal is a sign-in refused at a known account: the address, provider
// account or passkey it came with leads to Account, and the sign-in was turned
// down there. Whoever made the attempt has proved nothing; the account is what
// it was made against, which is what the audit log records it under.
type Refusal struct {
	Account uuid.UUID
	Err     error
}

func (r *Refusal) Error() string { return r.Err.Error() }
func (r *Refusal) Unwrap() error { return r.Err }

// RefusedAt wraps err as a refusal at account. errors.Is still sees err.
func RefusedAt(account uuid.UUID, err error) error {
	return &Refusal{Account: account, Err: err}
}

// RefusedAccount is the account a refused sign-in was made against, or
// uuid.Nil when err names none (the address has no account, or the refusal
// came before any account was known).
func RefusedAccount(err error) uuid.UUID {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Account
	}
	return uuid.Nil
}

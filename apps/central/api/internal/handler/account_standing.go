package handler

import (
	"context"

	"github.com/google/uuid"
)

// EndedAgents tells whether the access behind a token ended
// (serviceclient.Operated).
type EndedAgents interface {
	ClientEnded(ctx context.Context, clientID string) (bool, error)
	AccountEnded(ctx context.Context, userID uuid.UUID) (bool, error)
}

// AccountStanding is what stops an account from being issued a token beside its
// being suspended. The token hook and the evaluation of a permission both go by
// it, so that nobody is allowed what they could not get a token for.
type AccountStanding struct {
	// Agents tells of accounts whose agent's access ended; nil: none do.
	Agents EndedAgents
	// IsTestAccount is set where test accounts are off; nil lets them be.
	IsTestAccount func(ctx context.Context, id uuid.UUID) (bool, error)
}

// Stopped says why the account is issued nothing, or "".
func (s AccountStanding) Stopped(ctx context.Context, id uuid.UUID) (string, error) {
	if s.Agents != nil {
		if over, err := s.Agents.AccountEnded(ctx, id); err != nil || over {
			return "the agent's access ended", err
		}
	}
	if s.IsTestAccount != nil {
		if is, err := s.IsTestAccount(ctx, id); err != nil || is {
			return "test accounts are off", err
		}
	}
	return "", nil
}

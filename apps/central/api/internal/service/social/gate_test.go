package social

import (
	"errors"
	"testing"

	"authway/apps/central/api/pkg/invitation"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type stubGate struct {
	answer invitation.Admission
	err    error
	calls  int
	joined []uuid.UUID
}

func (s *stubGate) Joined(_, userID uuid.UUID, _ string) error {
	s.joined = append(s.joined, userID)
	return nil
}

func (s *stubGate) Admits(uuid.UUID, string) (invitation.Admission, error) {
	s.calls++
	return s.answer, s.err
}

// The gate governs whether social sign-in may *create* an account. Every
// answer other than a clean "yes, invited" must deny, because the failure mode
// being guarded against is silently reopening self-registration.
func TestAdmits(t *testing.T) {
	tenantID := uuid.New()
	logger := zap.NewNop()

	cases := []struct {
		name string
		gate InvitationGate
		want invitation.Admission
	}{
		{"invited address is allowed", &stubGate{answer: invitation.Admitted}, invitation.Admitted},
		{"an address to approve is asked about", &stubGate{answer: invitation.ByApproval}, invitation.ByApproval},
		{"uninvited address is denied", &stubGate{}, invitation.NotAdmitted},
		{"lookup error denies (fails closed)", &stubGate{answer: invitation.Admitted, err: errors.New("db down")}, invitation.NotAdmitted},
		{"unwired gate denies (fails closed)", nil, invitation.NotAdmitted},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := admits(tc.gate, logger, tenantID, "someone@example.com"); got != tc.want {
				t.Errorf("admits = %v, want %v", got, tc.want)
			}
		})
	}
}

// The tenant is part of the question: an invitation into one organisation must
// not admit the same address to another. The gate receives both, so this pins
// that the caller actually consults it rather than short-circuiting.
func TestAdmits_ConsultsGate(t *testing.T) {
	gate := &stubGate{answer: invitation.Admitted}
	if admits(gate, zap.NewNop(), uuid.New(), "someone@example.com") != invitation.Admitted {
		t.Fatal("expected allow")
	}
	if gate.calls != 1 {
		t.Errorf("gate consulted %d times, want exactly 1", gate.calls)
	}
}

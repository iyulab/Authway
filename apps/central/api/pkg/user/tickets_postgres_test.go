package user

import (
	"errors"
	"sync"
	"testing"
	"time"

	"authway/apps/central/api/pkg/tenant"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

func TestTickets_AreUsedOnceAtTheirOwnClientWithinTheirLifetime(t *testing.T) {
	db := setupPostgres(t)
	ts := tenant.NewService(db)
	tn := freshTenant(t, db, ts)
	svc := NewService(db, zap.NewNop())
	u, err := svc.Create(tn.ID, &CreateUserRequest{Email: "ticket-" + uuid.NewString()[:8] + "@example.com", Name: "T", Kind: KindAutomation})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Delete(&User{}, "id = ?", u.ID) })
	if !u.IsAutomation() || u.HasAWayIn(0) {
		t.Fatalf("created %+v, want an automation account with no way in", u)
	}

	tickets := NewTickets(db)
	secret, expires, err := tickets.Issue(u.ID, "client-a")
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(expires); d <= 0 || d > TicketLifetime {
		t.Errorf("expires in %v, want within %v", d, TicketLifetime)
	}
	var stored SignInTicket
	db.First(&stored, "user_id = ?", u.ID)
	if stored.TokenHash == secret || stored.TokenHash == "" {
		t.Error("the ticket is stored as it was given out")
	}

	if _, err := tickets.Redeem(secret, "client-b"); !errors.Is(err, ErrTicketNotValid) {
		t.Errorf("at another client: %v, want ErrTicketNotValid", err)
	}
	// Two presentations at once: one wins.
	var wins, losses int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := tickets.Redeem(secret, "client-a")
			mu.Lock()
			defer mu.Unlock()
			if err == nil && id == u.ID {
				wins++
			} else if errors.Is(err, ErrTicketNotValid) {
				losses++
			}
		}()
	}
	wg.Wait()
	if wins != 1 || losses != 3 {
		t.Errorf("%d won and %d lost, want 1 and 3", wins, losses)
	}

	late := NewTickets(db)
	old, _, err := late.Issue(u.ID, "client-a")
	if err != nil {
		t.Fatal(err)
	}
	late.now = func() time.Time { return time.Now().Add(TicketLifetime + time.Second) }
	if _, err := late.Redeem(old, "client-a"); !errors.Is(err, ErrTicketNotValid) {
		t.Errorf("expired: %v, want ErrTicketNotValid", err)
	}
	if _, err := tickets.Redeem("", "client-a"); !errors.Is(err, ErrTicketNotValid) {
		t.Errorf("empty: %v, want ErrTicketNotValid", err)
	}
	if _, err := svc.Create(tn.ID, &CreateUserRequest{Email: "pw-" + uuid.NewString()[:8] + "@example.com", Name: "T", Kind: KindAutomation, Password: "long-enough-1"}); err == nil {
		t.Error("an automation account was created with a password")
	}
}

package user

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"authway/apps/central/api/pkg/crypto"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type moving struct {
	db        *gorm.DB
	svc       Service
	addresses *Addresses
	tenant    uuid.UUID
}

func newMoving(t *testing.T) *moving {
	t.Helper()
	db := setupPostgres(t)
	svc, ts := newTestService(t, db)
	seal, err := crypto.NewCipher("")
	if err != nil {
		t.Fatal(err)
	}
	return &moving{db: db, svc: svc, addresses: NewAddresses(db, seal), tenant: freshTenant(t, db, ts).ID}
}

func (m *moving) address() string { return fmt.Sprintf("move-%s@example.com", uuid.NewString()[:8]) }

// person is an account with a password and a proved address.
func (m *moving) person(t *testing.T) *User {
	t.Helper()
	u := newAccount(t, m.svc, m.tenant, "correct-horse-9")
	t.Cleanup(func() { m.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID) })
	if err := m.svc.UpdateEmailVerified(u.ID, true); err != nil {
		t.Fatal(err)
	}
	return m.now(t, u)
}

func (m *moving) now(t *testing.T, u *User) *User {
	t.Helper()
	got, err := m.svc.GetByID(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (m *moving) exec(t *testing.T, statement string, with ...any) {
	t.Helper()
	if err := m.db.Exec(statement, with...).Error; err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func (m *moving) count(t *testing.T, query string, with ...any) (n int64) {
	t.Helper()
	if err := m.db.Raw(query, with...).Scan(&n).Error; err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (m *moving) move(t *testing.T, u *User, to string) *Moved {
	t.Helper()
	moved, err := m.addresses.Move(u.ID, m.now(t, u).Email, to, "en")
	if err != nil {
		t.Fatalf("Move to %s: %v", to, err)
	}
	return moved
}

func (m *moving) passkey(t *testing.T, u *User, at time.Time) {
	t.Helper()
	m.exec(t, `INSERT INTO user_passkeys (id, tenant_id, user_id, credential_id, public_key, name, created_at) VALUES (?, ?, ?, ?, ?, 'key', ?)`,
		uuid.New(), u.TenantID, u.ID, []byte(uuid.NewString()), []byte("key"), at)
}

func TestMove_TheAccountHasTheNewAddressAndTheOldOneIsHeld(t *testing.T) {
	m := newMoving(t)
	u, to := m.person(t), m.address()
	m.exec(t, `INSERT INTO password_resets (id, user_id, token_hash, expires_at) VALUES (?, ?, ?, now() + interval '1 hour')`, uuid.New(), u.ID, uuid.NewString())
	m.exec(t, `INSERT INTO invitations (id, tenant_id, email, token_hash, status, expires_at) VALUES (?, ?, ?, ?, 'pending', now() + interval '1 day')`, uuid.New(), m.tenant, to, uuid.NewString())
	m.exec(t, `INSERT INTO signup_requests (tenant_id, email, expires_at) VALUES (?, ?, now() + interval '1 day')`, m.tenant, to)

	moved := m.move(t, u, "  "+to[:1]+to[1:])

	got := m.now(t, u)
	if got.Email != to || !got.EmailVerified || got.PasswordHash != u.PasswordHash {
		t.Errorf("account = %s verified %v, password kept %v; want %s, proved, with its password", got.Email, got.EmailVerified, got.PasswordHash == u.PasswordHash, to)
	}
	if moved.From != u.Email || moved.UndoToken == "" || moved.Until.Sub(moved.At) != AddressHeldFor {
		t.Errorf("moved = %+v", moved)
	}
	if n := m.count(t, `SELECT count(*) FROM password_resets WHERE user_id = ?`, u.ID); n != 0 {
		t.Error("a reset mailed to the old address still works")
	}
	if n := m.count(t, `SELECT count(*) FROM invitations WHERE email = ? AND status = 'accepted' AND accepted_user_id = ?`, to, u.ID); n != 1 {
		t.Error("the invitation of the new address is still open")
	}
	if n := m.count(t, `SELECT count(*) FROM signup_requests WHERE email = ? AND status = 'waiting'`, to); n != 0 {
		t.Error("the sign-up request of the new address still waits")
	}

	if _, err := m.svc.Create(m.tenant, &CreateUserRequest{Email: u.Email, Name: "Stranger"}); !errors.Is(err, ErrAddressHeld) {
		t.Errorf("an account for the held address: %v, want ErrAddressHeld", err)
	}
	other := m.person(t)
	if _, err := m.addresses.Move(other.ID, other.Email, u.Email, "en"); !errors.Is(err, ErrAddressTaken) {
		t.Errorf("another account moving to the held address: %v, want ErrAddressTaken", err)
	}
	if m.now(t, other).Email != other.Email {
		t.Error("the refused move changed the account")
	}

	// Its time is up.
	m.exec(t, `UPDATE held_addresses SET held_until = now() - interval '1 minute' WHERE user_id = ?`, u.ID)
	if _, _, err := m.addresses.Undo(moved.UndoToken); !errors.Is(err, ErrNoSuchChange) {
		t.Errorf("undoing after the hold: %v, want ErrNoSuchChange", err)
	}
	m.move(t, other, u.Email)
}

func TestMove_RefusesWhatIsTakenAndWhatWasBegunElsewhere(t *testing.T) {
	m := newMoving(t)
	u, other := m.person(t), m.person(t)
	if _, err := m.addresses.Move(u.ID, u.Email, other.Email, "en"); !errors.Is(err, ErrAddressTaken) {
		t.Errorf("a taken address: %v, want ErrAddressTaken", err)
	}
	if holder, _ := m.addresses.Holder(m.tenant, u.Email); holder != uuid.Nil {
		t.Error("a refused move held the address")
	}
	if _, err := m.addresses.Move(u.ID, "elsewhere@example.com", m.address(), "en"); !errors.Is(err, ErrAddressMoved) {
		t.Errorf("begun at another address: %v, want ErrAddressMoved", err)
	}
}

// An address nobody proved was no way into the account, so its mailbox gets
// none now.
func TestMove_AnUnprovedAddressIsNotLeft(t *testing.T) {
	m := newMoving(t)
	u := newAccount(t, m.svc, m.tenant, "correct-horse-9")
	t.Cleanup(func() { m.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID) })
	if _, err := m.addresses.Move(u.ID, u.Email, m.address(), "en"); !errors.Is(err, ErrAddressMoved) {
		t.Errorf("Move = %v, want ErrAddressMoved", err)
	}
	if got := m.now(t, u); got.Email != u.Email || got.EmailVerified {
		t.Errorf("account = %s, verified %v; want it as it was", got.Email, got.EmailVerified)
	}
}

func TestUndo_GivesTheAccountBackWithoutWhatWasAddedSince(t *testing.T) {
	m := newMoving(t)
	u := m.person(t)
	m.passkey(t, u, time.Now().Add(-8*24*time.Hour))
	// Added before the account was moved, as whoever takes one over does.
	m.passkey(t, u, time.Now().Add(-time.Hour))
	moved := m.move(t, u, m.address())
	m.passkey(t, u, time.Now().Add(time.Second))
	if err := m.svc.LinkProvider(u.ID, ProviderLink{Provider: "google", Subject: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	m.exec(t, `UPDATE users SET totp_enabled = true, totp_secret = 's', totp_verified_at = now() + interval '1 second' WHERE id = ?`, u.ID)
	// Moved on: undoing the first change undoes this one too.
	second := m.move(t, u, m.address())
	m.exec(t, `INSERT INTO password_resets (id, user_id, token_hash, expires_at) VALUES (?, ?, ?, now() + interval '1 hour')`, uuid.New(), u.ID, uuid.NewString())

	if account, err := m.addresses.UndoneBy(moved.UndoToken); err != nil || account != u.ID {
		t.Fatalf("UndoneBy = %v, %v", account, err)
	}
	last := m.now(t, u).Email
	back, left, err := m.addresses.Undo(moved.UndoToken)
	if err != nil || left != last || back.Email != u.Email {
		t.Fatalf("Undo = %q, %v; want %q", left, err, last)
	}
	got := m.now(t, u)
	if got.Email != u.Email || !got.EmailVerified || got.PasswordHash != "" || got.TOTPEnabled || len(got.Identities) != 0 {
		t.Errorf("account = %s verified %v, password %v, second factor %v, %d provider accounts; want the old address and none of them",
			got.Email, got.EmailVerified, got.PasswordHash != "", got.TOTPEnabled, len(got.Identities))
	}
	if n := m.count(t, `SELECT count(*) FROM user_passkeys WHERE user_id = ?`, u.ID); n != 1 {
		t.Errorf("%d passkeys, want the one from long before the change", n)
	}
	if n := m.count(t, `SELECT count(*) FROM password_resets WHERE user_id = ?`, u.ID); n != 0 {
		t.Error("a reset mailed to the other address still works")
	}
	for name, token := range map[string]string{"the same link": moved.UndoToken, "the later change's link": second.UndoToken, "no token": ""} {
		if _, _, err := m.addresses.Undo(token); !errors.Is(err, ErrNoSuchChange) {
			t.Errorf("%s: %v, want ErrNoSuchChange", name, err)
		}
	}
}

// A second factor from before the change is the owner's.
func TestUndo_KeepsAnOlderSecondFactor(t *testing.T) {
	m := newMoving(t)
	u := m.person(t)
	m.exec(t, `UPDATE users SET totp_enabled = true, totp_secret = 's', totp_verified_at = now() - interval '8 days' WHERE id = ?`, u.ID)
	moved := m.move(t, u, m.address())
	if _, _, err := m.addresses.Undo(moved.UndoToken); err != nil {
		t.Fatal(err)
	}
	if !m.now(t, u).TOTPEnabled {
		t.Error("undoing took the second factor from before the change")
	}
}

func TestMove_TwoRacingForOneAddress(t *testing.T) {
	m := newMoving(t)
	to := m.address()
	people := []*User{m.person(t), m.person(t), m.person(t)}
	errs := make([]error, len(people)+1)
	var wg sync.WaitGroup
	for i, u := range people {
		wg.Go(func() { _, errs[i] = m.addresses.Move(u.ID, u.Email, to, "en") })
	}
	wg.Go(func() { _, errs[len(people)] = m.svc.Create(m.tenant, &CreateUserRequest{Email: to, Name: "New"}) })
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d of four got the address, want one: %v", won, errs)
	}
}

// Someone leaving an address and someone taking it at the same moment: the
// address is held, however the two fall.
func TestMove_AnAddressBeingLeftIsNotTakenOnTheWay(t *testing.T) {
	m := newMoving(t)
	for range 10 {
		leaving, arriving := m.person(t), m.person(t)
		var wg sync.WaitGroup
		var left, arrived, created error
		wg.Go(func() { _, left = m.addresses.Move(leaving.ID, leaving.Email, m.address(), "en") })
		wg.Go(func() { _, arrived = m.addresses.Move(arriving.ID, arriving.Email, leaving.Email, "en") })
		wg.Go(func() { _, created = m.svc.Create(m.tenant, &CreateUserRequest{Email: leaving.Email, Name: "New"}) })
		wg.Wait()
		if left != nil || arrived == nil || created == nil {
			t.Fatalf("left %v, arrived %v, created %v; want only the first to succeed", left, arrived, created)
		}
	}
}

func TestHeldAddresses_GoWithTheAccountAndWithTime(t *testing.T) {
	m := newMoving(t)
	gone, stays := m.person(t), m.person(t)
	m.move(t, gone, m.address())
	m.move(t, stays, m.address())
	if err := m.svc.Delete(gone.ID); err != nil {
		t.Fatal(err)
	}
	if holder, err := m.addresses.Holder(m.tenant, gone.Email); err != nil || holder != uuid.Nil {
		t.Errorf("the address of a deleted account is held for %v, %v", holder, err)
	}
	m.exec(t, `UPDATE held_addresses SET held_until = now() - interval '1 minute' WHERE user_id = ?`, stays.ID)
	if _, err := m.addresses.PurgeHeld(); err != nil {
		t.Fatal(err)
	}
	if n := m.count(t, `SELECT count(*) FROM held_addresses WHERE tenant_id = ?`, m.tenant); n != 0 {
		t.Errorf("%d held addresses left", n)
	}
}

// What was let in before an undo and writes after it leaves nothing behind.
func TestUndo_ARequestAlreadyLetInAddsNoWayIn(t *testing.T) {
	m := newMoving(t)
	u := m.person(t)
	m.exec(t, `UPDATE users SET password_hash = '' WHERE id = ?`, u.ID)
	moved := m.move(t, u, m.address())
	reset := uuid.New()
	m.exec(t, `INSERT INTO password_resets (id, user_id, token_hash, expires_at) VALUES (?, ?, ?, now() + interval '1 hour')`, reset, u.ID, uuid.NewString())
	admitted := m.now(t, u).CredentialState()
	if _, _, err := m.addresses.Undo(moved.UndoToken); err != nil {
		t.Fatal(err)
	}

	passkeys := NewPasskeyService(m.db, zap.NewNop())
	for name, refused := range map[string]struct{ got, want error }{
		"a password": {m.svc.ChangePassword(u.ID, &ChangePasswordRequest{NewPassword: "a-thiefs-password", AdmittedAs: admitted}), ErrCredentialsChanged},
		"a reset":    {m.svc.ResetPassword(u.ID, reset, "a-thiefs-password"), ErrResetOver},
		"a provider": {m.svc.LinkProvider(u.ID, ProviderLink{Provider: "google", Subject: uuid.NewString(), AddedIn: admitted}), ErrCredentialsChanged},
		"a passkey":  {passkeys.Add(&Passkey{TenantID: u.TenantID, UserID: u.ID, CredentialID: []byte(uuid.NewString()), PublicKey: []byte("k"), Name: "k", AddedIn: admitted}), ErrCredentialsChanged},
	} {
		if !errors.Is(refused.got, refused.want) {
			t.Errorf("%s: %v, want %v", name, refused.got, refused.want)
		}
	}
	if got := m.now(t, u); got.PasswordHash != "" || len(got.Identities) != 0 {
		t.Error("the account has a way in it did not have")
	}
}

// Describing an account writes nothing but what was asked for, however long
// ago it was read.
func TestUpdate_DoesNotBringBackAnAddress(t *testing.T) {
	m := newMoving(t)
	u, to := m.person(t), m.address()
	block := m.db.Begin()
	defer block.Rollback()
	if err := block.Exec(`SELECT 1 FROM users WHERE id = ? FOR UPDATE`, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	name := "Renamed"
	go func() {
		_, err := m.svc.Update(u.ID, &UpdateUserRequest{Name: &name})
		done <- err
	}()
	// The update has read the account by the time it waits for the lock.
	for deadline := time.Now().Add(10 * time.Second); m.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE 'UPDATE "users"%'`) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the update never waited")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := block.Exec(`UPDATE users SET email = ? WHERE id = ?`, to, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := block.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := m.now(t, u); got.Email != to || got.Name == nil || *got.Name != name {
		t.Errorf("account = %s, %v; want %s, %s", got.Email, got.Name, to, name)
	}
}

// The mail to an old address is due until it has gone out.
func TestNextToTell(t *testing.T) {
	m := newMoving(t)
	u := m.person(t)
	moved := m.move(t, u, m.address())
	next := func() *Told {
		t.Helper()
		for {
			old, err := m.addresses.NextToTell()
			if err != nil {
				t.Fatal(err)
			}
			if old == nil || old.TenantID == m.tenant {
				return old
			}
		}
	}
	due := func() { m.exec(t, `UPDATE held_addresses SET tell_after = now() WHERE user_id = ?`, u.ID) }

	old := next()
	if old == nil || old.Address != u.Email || old.UndoToken != moved.UndoToken || old.Locale != "en" {
		t.Fatalf("due = %+v, want the address the account left with its token", old)
	}
	if again := next(); again != nil {
		t.Error("due again at once")
	}
	due()
	if again := next(); again == nil || again.UndoToken != moved.UndoToken {
		t.Error("not due again after a mail that did not go out")
	}
	if err := m.addresses.HasBeenTold(old.ID); err != nil {
		t.Fatal(err)
	}
	due()
	if again := next(); again != nil {
		t.Error("due after its mail went out")
	}
	if _, err := m.addresses.UndoneBy(moved.UndoToken); err != nil {
		t.Errorf("the link no longer works once it was mailed: %v", err)
	}
}

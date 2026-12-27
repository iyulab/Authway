package handler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/mfa"
	"authway/apps/central/api/pkg/user"
)

// fakeMFAService is a minimal in-memory mfa.Service for handler tests — it
// exists to control Verify/VerifyRecoveryCode outcomes without a real DB or
// TOTP secret, not to re-test pkg/mfa's own logic.
type fakeMFAService struct {
	validTOTPCode     string
	validRecoveryCode string
	status            *mfa.MFAStatusResponse
	// enabled makes the fake behave as a user whose second factor is on:
	// a setup is refused, and a change needs one of the valid codes.
	enabled bool
	// resets counts the second factors turned off without proof.
	resets int
}

func (f *fakeMFAService) proven(proof string) bool {
	return !f.enabled || (proof != "" && (proof == f.validTOTPCode || proof == f.validRecoveryCode))
}

func (f *fakeMFAService) SetupTOTP(uuid.UUID) (*mfa.TOTPSetupResponse, error) {
	if f.enabled {
		return nil, mfa.ErrAlreadyEnabled
	}
	return &mfa.TOTPSetupResponse{Secret: "SECRET", Issuer: "Authway"}, nil
}

func (f *fakeMFAService) VerifyAndEnable(_ uuid.UUID, code string) (*mfa.RecoveryCodesResponse, error) {
	if code != f.validTOTPCode {
		return nil, apierror.NewPublic("invalid TOTP code")
	}
	return &mfa.RecoveryCodesResponse{RecoveryCodes: []string{"AAAA-BBBB-CCCC"}}, nil
}

func (f *fakeMFAService) Verify(_ uuid.UUID, code string) (bool, error) {
	return code == f.validTOTPCode, nil
}

func (f *fakeMFAService) Disable(_ uuid.UUID, proof string) error {
	if !f.proven(proof) {
		return mfa.ErrProofRequired
	}
	return nil
}

func (f *fakeMFAService) Reset(uuid.UUID) error {
	f.resets++
	return nil
}

func (f *fakeMFAService) VerifyRecoveryCode(_ uuid.UUID, code string) (bool, error) {
	return code == f.validRecoveryCode, nil
}

func (f *fakeMFAService) RegenerateRecoveryCodes(_ uuid.UUID, proof string) (*mfa.RecoveryCodesResponse, error) {
	if !f.proven(proof) {
		return nil, mfa.ErrProofRequired
	}
	return &mfa.RecoveryCodesResponse{RecoveryCodes: []string{"DDDD-EEEE-FFFF"}}, nil
}

func (f *fakeMFAService) GetStatus(uuid.UUID) (*mfa.MFAStatusResponse, error) {
	if f.status != nil {
		return f.status, nil
	}
	return &mfa.MFAStatusResponse{Enabled: true}, nil
}

// fakeUserService is a minimal in-memory user.Service — a flat slice, not a
// map keyed by email, because the whole point of GetByEmailAndTenant's
// regression coverage is two users sharing an email across tenants.
type fakeUserService struct {
	// signIns counts the sign-ins recorded as the last login.
	signIns int
	users   []*user.User
}

func newFakeUserService(users ...*user.User) *fakeUserService {
	return &fakeUserService{users: users}
}

func (f *fakeUserService) Create(uuid.UUID, *user.CreateUserRequest) (*user.User, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *fakeUserService) GetByID(id uuid.UUID) (*user.User, error) {
	for _, u := range f.users {
		if u.ID == id {
			return u, nil
		}
	}
	return nil, fmt.Errorf("user not found")
}
func (f *fakeUserService) GetSoleAccountByEmail(email string) (*user.User, error) {
	var found []*user.User
	for _, u := range f.users {
		if u.Email == email {
			found = append(found, u)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return nil, fmt.Errorf("user not found")
}
func (f *fakeUserService) GetByProviderSubject(uuid.UUID, string, string) (*user.User, error) {
	return nil, user.ErrUserNotFound
}
func (f *fakeUserService) LinkProvider(uuid.UUID, user.ProviderLink) error { return nil }
func (f *fakeUserService) GetByEmailAndTenant(tenantID uuid.UUID, email string) (*user.User, error) {
	for _, u := range f.users {
		if u.Email == email && u.TenantID == tenantID {
			return u, nil
		}
	}
	return nil, fmt.Errorf("user not found")
}
func (f *fakeUserService) FindByEmail(tenantID uuid.UUID, email string) ([]*user.User, error) {
	var found []*user.User
	for _, u := range f.users {
		if strings.EqualFold(u.Email, email) && u.TenantID == tenantID {
			found = append(found, u)
		}
	}
	return found, nil
}
func (f *fakeUserService) Search(uuid.UUID, string, int, int) ([]*user.User, int64, error) {
	return nil, 0, nil
}
func (f *fakeUserService) AutomationByTenant(uuid.UUID, int, int) ([]*user.User, int64, error) {
	return nil, 0, nil
}
func (f *fakeUserService) GetByTenant(uuid.UUID, int, int) ([]*user.User, int64, error) {
	return nil, 0, fmt.Errorf("not implemented")
}
func (f *fakeUserService) Update(uuid.UUID, *user.UpdateUserRequest) (*user.User, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *fakeUserService) Delete(uuid.UUID) error { return fmt.Errorf("not implemented") }
func (f *fakeUserService) List(int, int) ([]*user.User, int64, error) {
	return nil, 0, fmt.Errorf("not implemented")
}
func (f *fakeUserService) VerifyPassword(*user.User, string) bool { return false }
func (f *fakeUserService) ChangePassword(uuid.UUID, *user.ChangePasswordRequest) error {
	return fmt.Errorf("not implemented")
}

// UnlinkProvider follows the real rule: an account keeps a way to sign in.
func (f *fakeUserService) UnlinkProvider(id uuid.UUID, provider string) error {
	u, err := f.GetByID(id)
	if err != nil {
		return err
	}
	at := 0
	for _, i := range u.Identities {
		if i.Provider == provider {
			at++
		}
	}
	if at == 0 {
		return user.ErrNotLinked
	}
	if at > 1 {
		return user.ErrSeveralLinked
	}
	if u.PasswordHash == "" && len(u.Identities) == 1 {
		return user.ErrLastSignInMethod
	}
	u.Identities = slices.DeleteFunc(u.Identities, func(i user.LinkedIdentity) bool { return i.Provider == provider })
	return nil
}

// UnlinkIdentity follows the same rule for one identity named by its id.
func (f *fakeUserService) UnlinkIdentity(userID, identityID uuid.UUID) error {
	u, err := f.GetByID(userID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(u.Identities, func(i user.LinkedIdentity) bool { return i.ID == identityID }) {
		return user.ErrNotLinked
	}
	if u.PasswordHash == "" && len(u.Identities) == 1 {
		return user.ErrLastSignInMethod
	}
	u.Identities = slices.DeleteFunc(u.Identities, func(i user.LinkedIdentity) bool { return i.ID == identityID })
	return nil
}
func (f *fakeUserService) UpdateLastLogin(uuid.UUID) error {
	f.signIns++
	return nil
}
func (f *fakeUserService) UpdateEmailVerified(uuid.UUID, bool) error        { return nil }
func (f *fakeUserService) ResetPassword(uuid.UUID, uuid.UUID, string) error { return nil }
func (f *fakeUserService) LeastPasswordLength(uuid.UUID) int                { return user.MinPasswordLength }

// fakeClientService is a minimal in-memory client.Service — only
// GetByClientID is exercised by AuthHandler.Login.
type fakeClientService struct {
	byClientID map[string]*client.Client
	createFn   func(*client.CreateClientRequest) (*client.Client, *client.ClientCredentials, error)
	drifts     []client.Drift
}

func newFakeClientService(clients ...*client.Client) *fakeClientService {
	f := &fakeClientService{byClientID: map[string]*client.Client{}}
	for _, cl := range clients {
		f.byClientID[cl.ClientID] = cl
	}
	return f
}

func (f *fakeClientService) Create(req *client.CreateClientRequest) (*client.Client, *client.ClientCredentials, error) {
	if f.createFn != nil {
		return f.createFn(req)
	}
	return nil, nil, fmt.Errorf("not implemented")
}
func (f *fakeClientService) GetByID(uuid.UUID) (*client.Client, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *fakeClientService) AllowsOrigin(string) (bool, error) { return false, nil }
func (f *fakeClientService) GetByClientID(clientID string) (*client.Client, error) {
	if c, ok := f.byClientID[clientID]; ok {
		return c, nil
	}
	return nil, fmt.Errorf("client not found")
}
func (f *fakeClientService) InForce(c *client.Client) bool { return c.Active }
func (f *fakeClientService) Enabled(c *client.Client) bool { return c.Active }
func (f *fakeClientService) TenantTurned(uuid.UUID, bool) error {
	return fmt.Errorf("not implemented")
}
func (f *fakeClientService) RegisteredBy(uuid.UUID, uuid.UUID, int, int) ([]*client.Client, int64, error) {
	return nil, 0, nil
}
func (f *fakeClientService) AudiencesOf(uuid.UUID) ([]string, error) { return nil, nil }
func (f *fakeClientService) GetByTenant(uuid.UUID, int, int) ([]*client.Client, int64, error) {
	return nil, 0, fmt.Errorf("not implemented")
}
func (f *fakeClientService) Update(uuid.UUID, *client.UpdateClientRequest) (*client.Client, client.SyncStatus, error) {
	return nil, client.SyncStatus{}, fmt.Errorf("not implemented")
}
func (f *fakeClientService) Delete(uuid.UUID) (client.SyncStatus, error) {
	return client.SyncStatus{}, fmt.Errorf("not implemented")
}
func (f *fakeClientService) List(int, int) ([]*client.Client, int64, error) {
	return nil, 0, fmt.Errorf("not implemented")
}
func (f *fakeClientService) ValidateClient(string, string) (*client.Client, error) {
	return nil, fmt.Errorf("not implemented")
}
func (f *fakeClientService) RegenerateSecret(uuid.UUID) (*client.ClientCredentials, client.SyncStatus, error) {
	return nil, client.SyncStatus{}, fmt.Errorf("not implemented")
}
func (f *fakeClientService) SyncAllClientsToHydra() (int, int, error) { return 0, 0, nil }
func (f *fakeClientService) EngineDrift() ([]client.Drift, error)     { return f.drifts, nil }
func (f *fakeClientService) EnsureAccountClient(uuid.UUID, string) (*client.Client, error) {
	return nil, errors.New("not used")
}
func (f *fakeClientService) EnsureConsoleClient(uuid.UUID, ...string) (*client.Client, error) {
	return nil, errors.New("not used")
}
func (f *fakeClientService) DeleteSystemClients(uuid.UUID) error { return nil }

// fakeClaimsService is a claims.Service nothing in the login path calls.
type fakeClaimsService struct{}

func (fakeClaimsService) List(context.Context, uuid.UUID, uuid.UUID) (claims.ClaimMap, error) {
	return nil, fmt.Errorf("not implemented")
}
func (fakeClaimsService) Patch(context.Context, uuid.UUID, uuid.UUID, map[string]any) (claims.ClaimMap, error) {
	return nil, fmt.Errorf("not implemented")
}

// allowedSignInMethods offers every method the client allows, as if the
// deployment had credentials for every provider.
type allowedSignInMethods struct{}

func (allowedSignInMethods) SignInMethodsFor(cl *client.Client) []string {
	out := []string{}
	for _, m := range []string{"email", "google", "github", "microsoft", "apple"} {
		if cl.AllowsSignInMethod(m) {
			out = append(out, m)
		}
	}
	return out
}

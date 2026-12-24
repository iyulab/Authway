package config

import (
	"strings"
	"testing"
)

// Test accounts sign anyone in without proof: the server starts with them only
// in an environment named as one where that is right.
func TestValidate_TestAccountsOnlyWhereTheyAreNamedSafe(t *testing.T) {
	refused := func(env string, on bool) bool {
		c := stagingConfig()
		c.App.Environment = env
		c.TestAccounts.Enabled = on
		err := c.Validate()
		return err != nil && strings.Contains(err.Error(), "AUTHWAY_TEST_ACCOUNTS_ENABLED")
	}
	for _, env := range []string{"development", "staging"} {
		if refused(env, true) {
			t.Errorf("on in %q: refused", env)
		}
	}
	for _, env := range []string{"", "production", "prod", "Staging", "demo"} {
		if !refused(env, true) {
			t.Errorf("on in %q: accepted", env)
		}
		if refused(env, false) {
			t.Errorf("off in %q: refused", env)
		}
	}
}

// The environment an installation is in when it does not say is development;
// that is no reason to let anyone in.
func TestLoad_TestAccountsNeedTheEnvironmentSaid(t *testing.T) {
	t.Setenv("AUTHWAY_TEST_ACCOUNTS_ENABLED", "true")
	t.Setenv("AUTHWAY_APP_ENVIRONMENT", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "AUTHWAY_TEST_ACCOUNTS_ENABLED") {
		t.Errorf("without an environment: %v, want a refusal", err)
	}
	t.Setenv("AUTHWAY_APP_ENVIRONMENT", "development")
	if c, err := Load(); err != nil || !c.TestAccounts.Enabled {
		t.Errorf("in development: %v", err)
	}
}

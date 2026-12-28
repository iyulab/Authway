package approle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxRoles       = 50
	maxPermissions = 500
	maxName        = 100
	maxDescription = 500
	// maxAge is the longest a max_age condition may be: as long as a session
	// may live.
	maxAge = 30 * 24 * 60 * 60

	// AccountPerson and AccountAutomation are the kinds of account a condition
	// may name.
	AccountPerson     = "person"
	AccountAutomation = "automation"
)

// word is what a role's key, and the resource and action of a permission, are
// made of: they stand in code, in tokens and in addresses.
var word = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// Role is what an application declares: a key code and tokens use, what people
// read, and what it allows.
type Role struct {
	Key         string       `json:"key"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Permissions []Permission `json:"permissions"`
}

// Permission allows an action on a type of the application's resources, under
// the conditions it names.
type Permission struct {
	Resource string     `json:"resource"`
	Action   string     `json:"action"`
	When     *Condition `json:"when,omitempty"`
}

// Condition is a closed set of what Authway can tell about a person and a
// sign-in. Every one that is named has to hold.
type Condition struct {
	// MaxAge is how many seconds ago the person may have signed in.
	MaxAge *int `json:"max_age,omitempty"`
	// MFA asks for a sign-in with a second factor or a passkey.
	MFA bool `json:"mfa,omitempty"`
	// AccountKind is "person" or "automation".
	AccountKind string `json:"account_kind,omitempty"`
}

// UnmarshalJSON refuses a condition that names something and says nothing of it,
// as a template that was not filled in does: the permission would hold without it.
func (w *Condition) UnmarshalJSON(raw []byte) error {
	var said map[string]json.RawMessage
	if json.Unmarshal(raw, &said) == nil {
		for name, value := range said {
			if v := string(value); v == "null" || v == `""` {
				return invalid("when."+name, "the condition %s has no value; leave it out or give it one", name)
			}
		}
	}
	type plain Condition
	read := json.NewDecoder(bytes.NewReader(raw))
	read.DisallowUnknownFields()
	return read.Decode((*plain)(w))
}

// Declaration is every role of an application, in the order it shows them.
type Declaration struct {
	Roles []Role `json:"roles"`
}

// ParseDeclaration reads a declaration. A member it does not know is refused:
// passed over, a condition written in a newer form would allow more than it says.
func ParseDeclaration(body []byte) (Declaration, error) {
	var d Declaration
	read := json.NewDecoder(bytes.NewReader(body))
	read.DisallowUnknownFields()
	err := read.Decode(&d)
	var typed *json.UnmarshalTypeError
	var unsaid *InvalidError
	switch {
	case errors.As(err, &unsaid):
		return Declaration{}, unsaid
	case errors.As(err, &typed) && typed.Field != "":
		return Declaration{}, invalid(typed.Field, "%s has the wrong type (%s)", typed.Field, typed.Value)
	case err != nil && strings.HasPrefix(err.Error(), "json: unknown field"):
		return Declaration{}, invalid("roles", "%s", strings.TrimPrefix(err.Error(), "json: "))
	case err != nil || read.More():
		return Declaration{}, invalid("roles", "send one JSON object with roles")
	}
	return d, nil
}

// clean returns the declaration as it is stored, or says what it may not hold.
func (d Declaration) clean() ([]Role, error) {
	if d.Roles == nil {
		return nil, invalid("roles", "send roles; an empty list declares none")
	}
	if len(d.Roles) > maxRoles {
		return nil, invalid("roles", "an application may declare at most %d roles", maxRoles)
	}
	roles, seen, permissions := make([]Role, len(d.Roles)), map[string]bool{}, 0
	for i, r := range d.Roles {
		at := func(field string) string { return fmt.Sprintf("roles[%d].%s", i, field) }
		if !word.MatchString(r.Key) {
			return nil, invalid(at("key"), "a role's key is 1 to 64 letters, digits and . _ : -, and starts with a letter or a digit")
		}
		if seen[strings.ToLower(r.Key)] {
			return nil, invalid(at("key"), "the key %q is declared twice; keys that differ only in case count as one", r.Key)
		}
		seen[strings.ToLower(r.Key)] = true
		if strings.TrimSpace(r.Name) == "" {
			r.Name = r.Key
		}
		var err error
		if r.Name, r.Description, err = cleanText(r.Name, r.Description, at("name"), at("description")); err != nil {
			return nil, err
		}
		if permissions += len(r.Permissions); permissions > maxPermissions {
			return nil, invalid(at("permissions"), "an application may declare at most %d permissions over all of its roles", maxPermissions)
		}
		r.Permissions = append([]Permission{}, r.Permissions...)
		for j, p := range r.Permissions {
			in := func(field string) string { return at(fmt.Sprintf("permissions[%d].%s", j, field)) }
			if !word.MatchString(p.Resource) {
				return nil, invalid(in("resource"), "a resource is 1 to 64 letters, digits and . _ : -")
			}
			if !word.MatchString(p.Action) {
				return nil, invalid(in("action"), "an action is 1 to 64 letters, digits and . _ : -")
			}
			if w := p.When; w != nil && *w == (Condition{}) {
				r.Permissions[j].When = nil
			} else if w != nil {
				if w.MaxAge != nil && (*w.MaxAge < 1 || *w.MaxAge > maxAge) {
					return nil, invalid(in("when.max_age"), "max_age is 1 to %d seconds", maxAge)
				}
				if w.AccountKind != "" && w.AccountKind != AccountPerson && w.AccountKind != AccountAutomation {
					return nil, invalid(in("when.account_kind"), "account_kind is %q or %q", AccountPerson, AccountAutomation)
				}
			}
		}
		roles[i] = r
	}
	return roles, nil
}

func invalid(field, reason string, args ...any) error {
	return &InvalidError{Field: field, Reason: fmt.Sprintf(reason, args...)}
}

func cleanText(name, description, nameField, descriptionField string) (string, string, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if name == "" || utf8.RuneCountInString(name) > maxName || !printable(name, false) {
		return "", "", invalid(nameField, "a name is 1 to %d characters on one line", maxName)
	}
	if utf8.RuneCountInString(description) > maxDescription || !printable(description, true) {
		return "", "", invalid(descriptionField, "a description is at most %d characters", maxDescription)
	}
	return name, description, nil
}

func printable(s string, lines bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && (r == '\n' || r == '\r' || r == '\t')) {
			return false
		}
	}
	return true
}

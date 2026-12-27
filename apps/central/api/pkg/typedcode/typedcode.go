// Package typedcode makes the codes a mail shows and a person types into the
// screen that asked for them.
package typedcode

import (
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"strings"
)

// A code is eight letters from an alphabet without vowels (no words, and
// nothing that reads as another letter or a digit) — the shape RFC 8628 §6.1
// recommends for codes people type, and the one the device sign-in uses.
const (
	alphabet = "BCDFGHJKLMNPQRSTVWXZ"
	// Length is how many letters a code has.
	Length = 8
	// MaxAttempts wrong codes end what the code was for.
	MaxAttempts = 5
)

// Generate returns a new code.
func Generate() (string, error) {
	b := make([]byte, Length)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b), nil
}

// Normalize reads a code as typed: any case, with or without the hyphen or
// spaces.
func Normalize(typed string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(typed) {
		if r != '-' && r != ' ' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Display is how a mail shows a code: XXXX-XXXX.
func Display(code string) string {
	return code[:4] + "-" + code[4:]
}

// Matches reports whether typed, already normalized, is code.
func Matches(code, typed string) bool {
	return len(typed) == Length && subtle.ConstantTimeCompare([]byte(code), []byte(typed)) == 1
}

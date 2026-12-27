package typedcode

import (
	"strings"
	"testing"
)

func TestACodeIsReadHoweverItIsTyped(t *testing.T) {
	for range 200 {
		code, err := Generate()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != Length || strings.Trim(code, alphabet) != "" {
			t.Fatalf("code %q is not %d letters from %s", code, Length, alphabet)
		}
		for _, typed := range []string{code, Display(code), strings.ToLower(Display(code)), " " + code[:4] + " " + code[4:] + " "} {
			if !Matches(code, Normalize(typed)) {
				t.Errorf("%q is not read as %s", typed, code)
			}
		}
	}
	for _, typed := range []string{"", "BCDF-GHJ", "BCDF-GHJL", "BCDF-GHJKL"} {
		if Matches("BCDFGHJK", Normalize(typed)) {
			t.Errorf("%q passes for BCDFGHJK", typed)
		}
	}
}

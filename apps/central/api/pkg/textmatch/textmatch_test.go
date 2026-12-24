package textmatch

import "testing"

func TestContains_TakesTheTextAsWritten(t *testing.T) {
	for text, want := range map[string]string{
		"":        `%%`,
		" kim ":   `%kim%`,
		"50%_a\\": `%50\%\_a\\%`,
	} {
		if got := Contains(text); got != want {
			t.Errorf("Contains(%q) = %q, want %q", text, got, want)
		}
	}
}

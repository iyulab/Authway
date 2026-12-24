// Package textmatch words a search for text as a database compares it.
package textmatch

import "strings"

var literal = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Contains is the pattern (I)LIKE matches in anything that holds text as it is
// written, without the white space around it. Empty text matches anything.
func Contains(text string) string { return "%" + literal.Replace(strings.TrimSpace(text)) + "%" }

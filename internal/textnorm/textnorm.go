package textnorm

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Normalize converts text to lowercase, strips Unicode diacritics/accents (NFD),
// and collapses consecutive whitespace into single spaces.
// Example: "Ángel   Ñandú" -> "angel nandu".
func Normalize(s string) string {
	if s == "" {
		return ""
	}

	decomposed := norm.NFD.String(s)
	var b strings.Builder
	b.Grow(len(decomposed))

	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}

	return strings.Join(strings.Fields(b.String()), " ")
}

// BuildFTSQuery sanitizes arbitrary user input into a safe SQLite FTS5 prefix query.
// It removes FTS5 special operators and syntax characters so user input can never cause
// syntax errors or FTS5 operator injection.
// Example: `Ángel "OR" (notas)*` -> `"angel"* "or"* "notas"*`.
func BuildFTSQuery(raw string) string {
	normalized := Normalize(raw)
	if normalized == "" {
		return ""
	}

	var tokens []string
	var cur strings.Builder

	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.Trim(cur.String(), "_-")
		cur.Reset()
		if tok == "" {
			return
		}
		tokens = append(tokens, `"`+tok+`"*`)
	}

	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()

	return strings.Join(tokens, " ")
}

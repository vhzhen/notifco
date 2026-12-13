package source

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Term codes are (year-1900)*10 + season, with season 1 (Winter), 5 (Spring)
// or 9 (Fall): "1271" is Winter 2027.

// termParts splits a term code into its calendar year and season digit.
func termParts(term TermCode) (year, season int, ok bool) {
	s := string(term)
	if len(s) != 4 {
		return 0, 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, 0, false
	}
	season = n % 10
	if season != 1 && season != 5 && season != 9 {
		return 0, 0, false
	}
	return 1900 + n/10, season, true
}

func makeTerm(year, season int) TermCode {
	return TermCode(fmt.Sprintf("%04d", (year-1900)*10+season))
}

// TermForDate returns the UW term a date falls in: January to April is
// Winter, May to August Spring, September to December Fall. Used only when the
// API cannot be asked (Terms/current), so the bot can still start and tell
// users UW is down instead of not starting at all.
func TermForDate(t time.Time) TermCode {
	season := 9
	switch m := t.Month(); {
	case m <= time.April:
		season = 1
	case m <= time.August:
		season = 5
	}
	return makeTerm(t.Year(), season)
}

// ValidTerm reports whether s is a well-formed term code.
func ValidTerm(term TermCode) bool {
	_, _, ok := termParts(term)
	return ok
}

// NextTerm returns the term after this one: Fall 2026 -> Winter 2027.
// It returns "" for a malformed code.
func NextTerm(term TermCode) TermCode {
	year, season, ok := termParts(term)
	if !ok {
		return ""
	}
	switch season {
	case 1:
		return makeTerm(year, 5)
	case 5:
		return makeTerm(year, 9)
	default:
		return makeTerm(year+1, 1)
	}
}

// ShortTermName is the compact form students use: "W27" for Winter 2027.
// It returns the code unchanged if it is malformed.
func ShortTermName(term TermCode) string {
	year, season, ok := termParts(term)
	if !ok {
		return string(term)
	}
	letter := map[int]string{1: "W", 5: "S", 9: "F"}[season]
	return fmt.Sprintf("%s%02d", letter, year%100)
}

// ParseTerm turns user input into a term code. It accepts the raw code
// ("1271") and the ways students write terms: "W27", "w2027", "Winter 2027",
// "2027 W", "winter27". Two-digit years are taken as 20xx.
func ParseTerm(input string) (TermCode, bool) {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" {
		return "", false
	}
	if t := TermCode(s); ValidTerm(t) && strings.IndexFunc(s, unicode.IsLetter) < 0 {
		return t, true
	}

	var letters, digits strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			// Order does not matter: "W27" and "2027 W" both work.
			letters.WriteRune(r)
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '/' || r == '.':
		default:
			return "", false
		}
	}

	season := 0
	switch l := letters.String(); l {
	case "w", "winter":
		season = 1
	case "s", "sp", "spring", "summer":
		season = 5
	case "f", "fall", "autumn":
		season = 9
	default:
		return "", false
	}

	year, err := strconv.Atoi(digits.String())
	if err != nil {
		return "", false
	}
	switch len(digits.String()) {
	case 2:
		year += 2000
	case 4:
	default:
		return "", false
	}
	if year < 1900 || year > 2899 {
		return "", false
	}
	return makeTerm(year, season), true
}

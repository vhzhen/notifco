package source

import "testing"

func TestParseTerm(t *testing.T) {
	cases := map[string]TermCode{
		"1271":        "1271",
		"W27":         "1271",
		"w27":         "1271",
		" W 27 ":      "1271",
		"w2027":       "1271",
		"Winter 2027": "1271",
		"winter27":    "1271",
		"2027 W":      "1271",
		"F26":         "1269",
		"Fall 2026":   "1269",
		"S27":         "1275",
		"Spring 2027": "1275",
	}
	for in, want := range cases {
		got, ok := ParseTerm(in)
		if !ok || got != want {
			t.Errorf("ParseTerm(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "1272", "X27", "W", "27", "W2", "W202", "winter 2027 please", "W27;drop", "12690"} {
		if got, ok := ParseTerm(bad); ok {
			t.Errorf("ParseTerm(%q) = %q, want rejection", bad, got)
		}
	}
}

func TestNextTerm(t *testing.T) {
	for in, want := range map[TermCode]TermCode{
		"1269": "1271", // Fall 2026 -> Winter 2027
		"1271": "1275",
		"1275": "1279",
		"1299": "1301", // Fall 2029 -> Winter 2030
		"bad":  "",
		"1262": "",
	} {
		if got := NextTerm(in); got != want {
			t.Errorf("NextTerm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShortTermName(t *testing.T) {
	for in, want := range map[TermCode]string{
		"1269": "F26", "1271": "W27", "1275": "S27", "1301": "W30", "x": "x",
	} {
		if got := ShortTermName(in); got != want {
			t.Errorf("ShortTermName(%q) = %q, want %q", in, got, want)
		}
	}
}

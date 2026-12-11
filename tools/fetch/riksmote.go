package main

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// Riksmote identifieras av startåret. 2025/26 startar 2025.
type Riksmote int

var reRM = regexp.MustCompile(`^(\d{4})/?(\d{2}|\d{4})$`)

func ParseRiksmote(s string) (Riksmote, error) {
	m := reRM.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("ogiltigt riksmöte %q, förväntat t.ex. 2025/26", s)
	}
	start, _ := strconv.Atoi(m[1])
	r := Riksmote(start)
	if start < 1971 || start > 2100 || (m[2] != r.end2() && m[2] != strconv.Itoa(start+1)) {
		return 0, fmt.Errorf("ogiltigt riksmöte %q", s)
	}
	return r, nil
}

// CurrentRiksmote: ett riksmöte öppnar i september.
func CurrentRiksmote(now time.Time) Riksmote {
	if now.Month() >= time.September {
		return Riksmote(now.Year())
	}
	return Riksmote(now.Year() - 1)
}

func (r Riksmote) end2() string {
	if int(r) == 1999 {
		return "2000" // riksdagen skriver 1999/2000
	}
	return fmt.Sprintf("%02d", (int(r)+1)%100)
}

// String ger riksdagens visningsform, t.ex. "2025/26".
func (r Riksmote) String() string { return fmt.Sprintf("%d/%s", int(r), r.end2()) }

// Compact ger formen i filnamn och dataset, t.ex. "202526".
func (r Riksmote) Compact() string { return fmt.Sprintf("%d%s", int(r), r.end2()) }

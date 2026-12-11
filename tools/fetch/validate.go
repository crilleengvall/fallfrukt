package main

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// All data från riksdagen behandlas som opålitlig. Varje fält som skrivs
// ut passerar en av funktionerna här; vid oväntat format avbryts körningen
// hellre än att trasig data skrivs.

var (
	reIID      = regexp.MustCompile(`^[0-9]{1,20}$`)
	reUUID     = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)
	reOldVotID = regexp.MustCompile(`^[0-9A-Za-zÅÄÖåäö]{1,40}$`) // före 2002/03, t.ex. "JuU01M5H"
	reBet      = regexp.MustCompile(`^[0-9A-Za-zÅÄÖåäö-]{1,20}$`)
	reDokID    = regexp.MustCompile(`^[0-9A-Za-zÅÄÖåäö-]{1,30}$`)
	rePunkt    = regexp.MustCompile(`^[0-9]{1,4}$`)
	reDel      = regexp.MustCompile(`d[0-9]{1,2}$`) // delsuffix på betänkanden, t.ex. HD01KU20d2
)

var giltigRost = map[string]bool{"Ja": true, "Nej": true, "Avstår": true, "Frånvarande": true}

var giltigAvser = map[string]bool{"sakfrågan": true, "motivfrågan": true, "frågan": true, "": true}

type fieldErr struct {
	field, value, why string
}

func (e fieldErr) Error() string {
	v := e.value
	if len(v) > 60 {
		v = v[:60] + "…"
	}
	return fmt.Sprintf("ogiltigt %s %q: %s", e.field, v, e.why)
}

func checkIID(s string) (string, error) {
	if !reIID.MatchString(s) {
		return "", fieldErr{"intressent_id", s, "ska vara 1–20 siffror"}
	}
	return s, nil
}

// checkVoteringID normaliserar UUID:n till versaler (API:et blandar
// skiftläge mellan endpoints).
func checkVoteringID(s string) (string, error) {
	if reUUID.MatchString(s) {
		return strings.ToUpper(s), nil
	}
	if reOldVotID.MatchString(s) {
		return s, nil
	}
	return "", fieldErr{"votering_id", s, "okänt format"}
}

func checkBet(s string) (string, error) {
	if !reBet.MatchString(s) {
		return "", fieldErr{"beteckning", s, "okänt format"}
	}
	return s, nil
}

func checkDokID(s string) (string, error) {
	if !reDokID.MatchString(s) {
		return "", fieldErr{"dok_id", s, "okänt format"}
	}
	return s, nil
}

func checkPunkt(s string) (int, error) {
	if !rePunkt.MatchString(s) {
		return 0, fieldErr{"punkt", s, "ska vara ett heltal"}
	}
	n, _ := strconv.Atoi(s)
	return n, nil
}

func checkRost(s string) (string, error) {
	if !giltigRost[s] {
		return "", fieldErr{"rost", s, "ska vara Ja, Nej, Avstår eller Frånvarande"}
	}
	return s, nil
}

func checkAvser(s string) (string, error) {
	if !giltigAvser[s] {
		return "", fieldErr{"avser", s, "okänt värde"}
	}
	return s, nil
}

func checkDatum(s string) (string, error) {
	// API:et ger ibland "2026-01-23 00:00:00"; vi sparar bara datumet.
	if len(s) == 19 && s[10] == ' ' {
		s = s[:10]
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Year() < 1971 || t.Year() > 2100 {
		return "", fieldErr{"datum", s, "ska vara ÅÅÅÅ-MM-DD"}
	}
	return s, nil
}

// checkText godkänner en rad text: giltig UTF-8, inga styrtecken,
// trimmad, högst max tecken. required avgör om tom sträng är fel.
func checkText(field, s string, max int, required bool) (string, error) {
	if !utf8.ValidString(s) {
		return "", fieldErr{field, s, "inte giltig UTF-8"}
	}
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", fieldErr{field, s, "saknas"}
	}
	if utf8.RuneCountInString(s) > max {
		return "", fieldErr{field, s, fmt.Sprintf("längre än %d tecken", max)}
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fieldErr{field, s, "innehåller styrtecken"}
		}
	}
	return s, nil
}

var (
	reBr   = regexp.MustCompile(`(?i)<br\s*/?>`)
	reTag  = regexp.MustCompile(`<[^>]*>`)
	reSp   = regexp.MustCompile(`[ \t\r\f\v]+`)
	reNlNl = regexp.MustCompile(`\n{3,}`)
)

// cleanHTMLText gör om riksdagens HTML-fragment (t.ex. utskottets förslag)
// till ren text. Resultatet escapas ändå i mallarna.
func cleanHTMLText(field, s string, max int) (string, error) {
	if !utf8.ValidString(s) {
		return "", fieldErr{field, s, "inte giltig UTF-8"}
	}
	s = reBr.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, " ", " ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSp.ReplaceAllString(l, " "))
	}
	s = reNlNl.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", fieldErr{field, s, fmt.Sprintf("längre än %d tecken", max)}
	}
	for _, r := range s {
		if r != '\n' && unicode.IsControl(r) {
			return "", fieldErr{field, s, "innehåller styrtecken"}
		}
	}
	return s, nil
}

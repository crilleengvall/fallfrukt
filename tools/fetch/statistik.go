package main

import (
	"fmt"
	"strings"
)

// Röststatistik räknas här i stället för i Liquid, så att byggtiden inte
// växer med antal ledamöter × voteringar.
//
// Partilinje för en votering = det röstalternativ (Ja/Nej/Avstår) som flest
// av partiets närvarande ledamöter valde. Vid lika finns ingen linje och
// voteringen räknas inte. Partilösa har ingen partilinje. Frånvaro räknas
// aldrig som avvikelse: den beror ofta på kvittning.

type Rostsiffror struct {
	Ja          int `json:"ja"`
	Nej         int `json:"nej"`
	Avstar      int `json:"avstar"`
	Franvarande int `json:"franvarande"`
	Totalt      int `json:"totalt"`
}

type Procent struct {
	Ja          string `json:"ja"`
	Nej         string `json:"nej"`
	Avstar      string `json:"avstar"`
	Franvarande string `json:"franvarande"`
}

type LedamotStat struct {
	Parti      string      `json:"parti"` // parti vid senaste votering
	Roster     Rostsiffror `json:"roster"`
	Procent    Procent     `json:"procent"`
	ILinje     int         `json:"i_linje"`
	Jamforbara int         `json:"jamforbara"` // voteringar där ledamoten röstade och partiet hade en linje
	AndelLinje string      `json:"andel_i_linje"`
}

type PartiStat struct {
	Ledamoter  int         `json:"ledamoter"` // med minst en röst under riksmötet
	Roster     Rostsiffror `json:"roster"`
	Procent    Procent     `json:"procent"`
	ILinje     int         `json:"i_linje"`
	Jamforbara int         `json:"jamforbara"`
	AndelLinje string      `json:"andel_i_linje"`
	Enig       int         `json:"enig"`       // voteringar där alla närvarande röstade lika
	Voteringar int         `json:"voteringar"` // voteringar där partiet hade närvarande ledamöter
	AndelEnig  string      `json:"andel_enig"`
}

type StatistikFil struct {
	RM        string                 `json:"rm"`
	Ledamoter map[string]LedamotStat `json:"ledamoter"`
	Partier   map[string]PartiStat   `json:"partier"`
}

func (r *Rostsiffror) add(rost string) {
	switch rost {
	case "Ja":
		r.Ja++
	case "Nej":
		r.Nej++
	case "Avstår":
		r.Avstar++
	case "Frånvarande":
		r.Franvarande++
	}
	r.Totalt++
}

func (r Rostsiffror) procent() Procent {
	return Procent{pct(r.Ja, r.Totalt), pct(r.Nej, r.Totalt), pct(r.Avstar, r.Totalt), pct(r.Franvarande, r.Totalt)}
}

// pct formaterar en andel med en decimal och svenskt decimalkomma.
// Tom sträng om nämnaren är noll, så att mallen kan skriva "–".
func pct(n, d int) string {
	if d == 0 {
		return ""
	}
	// Heltalsaritmetik med avrundning: deterministiskt på alla plattformar.
	t := (n*2000 + d) / (2 * d) // promille, avrundat
	return strings.Replace(fmt.Sprintf("%d.%d", t/10, t%10), ".", ",", 1)
}

func partilinje(c Rostsiffror) (string, bool) {
	best, n, tie := "", -1, false
	for _, kv := range []struct {
		r string
		n int
	}{{"Ja", c.Ja}, {"Nej", c.Nej}, {"Avstår", c.Avstar}} {
		switch {
		case kv.n > n:
			best, n, tie = kv.r, kv.n, false
		case kv.n == n:
			tie = true
		}
	}
	if n <= 0 || tie {
		return "", false
	}
	return best, true
}

func computeStatistik(rm Riksmote, rader []rostRad, vots map[string]*Votering) StatistikFil {
	// Partiets fördelning per votering.
	type vp struct{ vot, parti string }
	perParti := map[vp]*Rostsiffror{}
	for _, r := range rader {
		k := vp{r.VotID, r.Parti}
		if perParti[k] == nil {
			perParti[k] = &Rostsiffror{}
		}
		perParti[k].add(r.Rost)
	}
	linje := map[vp]string{}
	ps := map[string]*PartiStat{}
	for k, c := range perParti {
		if k.parti == "-" {
			continue
		}
		p := ps[k.parti]
		if p == nil {
			p = &PartiStat{}
			ps[k.parti] = p
		}
		närv := c.Ja + c.Nej + c.Avstar
		if närv == 0 {
			continue
		}
		p.Voteringar++
		if c.Ja == närv || c.Nej == närv || c.Avstar == närv {
			p.Enig++
		}
		if l, ok := partilinje(*c); ok {
			linje[k] = l
		}
	}

	type senast struct{ datum, vot string }
	ls := map[string]*LedamotStat{}
	last := map[string]senast{}
	ledPerParti := map[string]map[string]bool{}
	for _, r := range rader {
		if r.IID == "" {
			continue
		}
		s := ls[r.IID]
		if s == nil {
			s = &LedamotStat{}
			ls[r.IID] = s
		}
		s.Roster.add(r.Rost)
		d := vots[r.VotID].Datum
		if cur := (senast{d, r.VotID}); cur.datum > last[r.IID].datum || (cur.datum == last[r.IID].datum && cur.vot > last[r.IID].vot) {
			last[r.IID] = cur
			s.Parti = r.Parti
		}
		if r.Parti != "-" {
			if ledPerParti[r.Parti] == nil {
				ledPerParti[r.Parti] = map[string]bool{}
			}
			ledPerParti[r.Parti][r.IID] = true
		}
		if r.Rost == "Frånvarande" {
			continue
		}
		if l, ok := linje[vp{r.VotID, r.Parti}]; ok {
			s.Jamforbara++
			p := ps[r.Parti]
			p.Jamforbara++
			if r.Rost == l {
				s.ILinje++
				p.ILinje++
			}
		}
	}
	for _, r := range rader {
		if r.Parti != "-" {
			ps[r.Parti].Roster.add(r.Rost)
		}
	}

	out := StatistikFil{RM: rm.String(), Ledamoter: map[string]LedamotStat{}, Partier: map[string]PartiStat{}}
	for id, s := range ls {
		s.Procent = s.Roster.procent()
		s.AndelLinje = pct(s.ILinje, s.Jamforbara)
		out.Ledamoter[id] = *s
	}
	for k, p := range ps {
		p.Ledamoter = len(ledPerParti[k])
		p.Procent = p.Roster.procent()
		p.AndelLinje = pct(p.ILinje, p.Jamforbara)
		p.AndelEnig = pct(p.Enig, p.Voteringar)
		out.Partier[k] = *p
	}
	return out
}

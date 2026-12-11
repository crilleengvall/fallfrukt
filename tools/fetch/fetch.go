package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	maxBulkZip     = 64 << 20
	maxPersonlista = 32 << 20
	maxPerson      = 2 << 20
	maxDoklista    = 32 << 20
	maxDokstatus   = 16 << 20
	maxVotering    = 2 << 20

	maxNamn    = 100
	maxRubrik  = 500
	maxForslag = 20000
	maxPerVot  = 400 // 349 ledamöter + marginal
)

type Fetcher struct {
	c    *Client
	root string
	log  *log.Logger

	// Rimlighetsgräns för antal tjänstgörande i personlistan (349 + ersättare).
	minPersoner, maxPersoner int

	// Allt som ska skrivas samlas här och skrivs först när hela körningen
	// lyckats, så att ett avbrott aldrig lämnar halvskriven data.
	files     map[string][]byte
	staleDirs map[string]map[string]bool
}

func (f *Fetcher) put(path string, v any) error {
	b, err := marshalStable(v)
	if err != nil {
		return err
	}
	f.putRaw(path, b)
	return nil
}

func (f *Fetcher) putRaw(path string, b []byte) {
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[path] = b
}

func (f *Fetcher) commit() error {
	paths := make([]string, 0, len(f.files))
	for p := range f.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	changed := 0
	for _, p := range paths {
		ch, err := writeIfChanged(p, f.files[p])
		if err != nil {
			return err
		}
		if ch {
			changed++
		}
	}
	removed := 0
	for dir, keep := range f.staleDirs {
		n, err := removeStale(dir, keep)
		if err != nil {
			return err
		}
		removed += n
	}
	f.log.Printf("klart: %d filer ändrade, %d borttagna, %d oförändrade", changed, removed, len(paths)-changed)
	return nil
}

func (f *Fetcher) data(p ...string) string {
	return filepath.Join(append([]string{f.root, "_data"}, p...)...)
}

func (f *Fetcher) Run(ctx context.Context, rms []Riksmote) error {
	var existing []Ledamot
	if _, err := readJSON(f.data("ledamoter.json"), &existing); err != nil {
		return err
	}

	needIID := map[string]bool{}
	partierSedda := map[string]bool{}
	for _, rm := range rms {
		iids, partier, err := f.runRiksmote(ctx, rm)
		if err != nil {
			return fmt.Errorf("riksmöte %s: %w", rm, err)
		}
		for k := range iids {
			needIID[k] = true
		}
		for k := range partier {
			partierSedda[k] = true
		}
	}

	refs, refLed, err := f.referenser()
	if err != nil {
		return err
	}
	if err := f.runArkiv(ctx, refs); err != nil {
		return err
	}
	for _, id := range refLed {
		needIID[id] = true
	}

	ledamoter, err := f.ledamoter(ctx, existing, needIID)
	if err != nil {
		return err
	}
	if err := f.planLedamoterOchPartier(ledamoter, partierSedda); err != nil {
		return err
	}
	if err := f.planRiksmoten(rms); err != nil {
		return err
	}
	return f.commit()
}

type RiksmoteRef struct {
	Kod  string `json:"kod"`  // nyckel i _data/voteringar, statistik, roster
	Namn string `json:"namn"` // t.ex. 2025/26
}

// planRiksmoten listar alla riksmöten som har data, nyast först, så att
// mallarna kan visa dem utan att känna till dem i förväg.
func (f *Fetcher) planRiksmoten(rms []Riksmote) error {
	set := map[Riksmote]bool{}
	for _, rm := range rms {
		set[rm] = true
	}
	entries, err := os.ReadDir(f.data("voteringar"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if rm, err := ParseRiksmote(strings.TrimSuffix(e.Name(), ".json")); err == nil && strings.HasSuffix(e.Name(), ".json") {
			set[rm] = true
		}
	}
	list := make([]Riksmote, 0, len(set))
	for rm := range set {
		list = append(list, rm)
	}
	sort.Slice(list, func(i, j int) bool { return list[i] > list[j] })
	refs := make([]RiksmoteRef, len(list))
	for i, rm := range list {
		refs[i] = RiksmoteRef{Kod: rm.Compact(), Namn: rm.String()}
	}
	return f.put(f.data("riksmoten.json"), refs)
}

// ---- voteringar ----

func (f *Fetcher) runRiksmote(ctx context.Context, rm Riksmote) (iids, partier map[string]bool, err error) {
	f.log.Printf("%s: hämtar bulkfil", rm)
	zb, err := f.c.Get(ctx, "/dataset/votering/votering-"+rm.Compact()+".csv.zip", nil, maxBulkZip)
	var rader []rostRad
	switch {
	case errors.Is(err, errNotFound):
		f.log.Printf("%s: ingen bulkfil ännu, inga voteringar", rm)
	case err != nil:
		return nil, nil, err
	default:
		if rader, err = parseBulkZip(zb, rm); err != nil {
			return nil, nil, err
		}
	}

	vots, roster, err := aggregate(rader)
	if err != nil {
		return nil, nil, err
	}

	var old VoteringFil
	if _, err := readJSON(f.data("voteringar", rm.Compact()+".json"), &old); err != nil {
		return nil, nil, err
	}
	if err := f.addMetadata(ctx, rm, vots, old.Voteringar, false); err != nil {
		return nil, nil, err
	}

	list := make([]Votering, 0, len(vots))
	partier = map[string]bool{}
	for _, v := range vots {
		if v.Datum == "" || v.Titel == "" {
			return nil, nil, fmt.Errorf("votering %s saknar datum eller titel efter hämtning", v.ID)
		}
		list = append(list, *v)
		for p := range v.Utfall {
			partier[p] = true
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Datum != b.Datum {
			return a.Datum < b.Datum
		}
		if a.Beteckning != b.Beteckning {
			return a.Beteckning < b.Beteckning
		}
		if a.Punkt != b.Punkt {
			return a.Punkt < b.Punkt
		}
		if a.Avser != b.Avser {
			return a.Avser < b.Avser
		}
		return a.ID < b.ID
	})
	if err := f.put(f.data("voteringar", rm.Compact()+".json"), VoteringFil{RM: rm.String(), Voteringar: list}); err != nil {
		return nil, nil, err
	}
	if err := f.put(f.data("statistik", rm.Compact()+".json"), computeStatistik(rm, rader, vots)); err != nil {
		return nil, nil, err
	}

	dir := f.data("roster", rm.Compact())
	keep := map[string]bool{}
	iids = map[string]bool{}
	for iid, r := range roster {
		iids[iid] = true
		keep[iid+".json"] = true
		if err := f.put(filepath.Join(dir, iid+".json"), r); err != nil {
			return nil, nil, err
		}
	}
	if f.staleDirs == nil {
		f.staleDirs = map[string]map[string]bool{}
	}
	f.staleDirs[dir] = keep
	f.log.Printf("%s: %d voteringar, %d ledamöter med röster", rm, len(list), len(roster))
	return iids, partier, nil
}

// aggregate bygger voteringar med utfall per parti och röstlängd per ledamot.
// Avbryter om bulkfilen är inkonsekvent.
func aggregate(rader []rostRad) (map[string]*Votering, map[string]map[string]string, error) {
	vots := map[string]*Votering{}
	roster := map[string]map[string]string{}
	for _, r := range rader {
		v := vots[r.VotID]
		if v == nil {
			v = &Votering{ID: r.VotID, Datum: r.Datum, Beteckning: r.Bet, Punkt: r.Punkt, Avser: r.Avser, Utfall: map[string]Utfall{}}
			vots[r.VotID] = v
		} else if v.Datum != r.Datum || v.Beteckning != r.Bet || v.Punkt != r.Punkt || v.Avser != r.Avser {
			return nil, nil, fmt.Errorf("votering %s: rader med olika datum/beteckning/punkt/avser", r.VotID)
		}
		u := v.Utfall[r.Parti]
		u.add(r.Rost)
		v.Utfall[r.Parti] = u
		v.Totalt.add(r.Rost)
		if t := v.Totalt; t.Ja+t.Nej+t.Avstar+t.Franvarande > maxPerVot {
			return nil, nil, fmt.Errorf("votering %s: fler än %d röster", r.VotID, maxPerVot)
		}
		if r.IID == "" {
			continue
		}
		m := roster[r.IID]
		if m == nil {
			m = map[string]string{}
			roster[r.IID] = m
		}
		if _, dup := m[r.VotID]; dup {
			return nil, nil, fmt.Errorf("votering %s: ledamot %s förekommer två gånger", r.VotID, r.IID)
		}
		m[r.VotID] = r.Rost
	}
	return vots, roster, nil
}

type punktInfo struct{ rubrik, forslag string }

type betInfo struct {
	dokID, titel string
	punkter      map[int]punktInfo
}

// addMetadata sätter rubrik, titel, förslag och dok_id. Redan hämtad
// metadata återanvänds från förra körningen, så bara nya voteringar kostar
// anrop mot riksdagen.
func (f *Fetcher) addMetadata(ctx context.Context, rm Riksmote, vots map[string]*Votering, old []Votering, tolerant bool) error {
	cache := map[string]Votering{}
	for _, v := range old {
		cache[v.ID] = v
	}
	behov := map[string][]*Votering{} // beteckning -> voteringar som saknar metadata
	for id, v := range vots {
		if c, ok := cache[id]; ok && c.Titel != "" {
			v.Rubrik, v.Titel, v.Forslag, v.DokID = c.Rubrik, c.Titel, c.Forslag, c.DokID
			if v.Datum == "" {
				v.Datum = c.Datum
			}
			continue
		}
		behov[v.Beteckning] = append(behov[v.Beteckning], v)
	}
	if len(behov) == 0 {
		return nil
	}

	betDok, err := f.betankanden(ctx, rm)
	if err != nil {
		return err
	}
	bets := make([]string, 0, len(behov))
	for b := range behov {
		bets = append(bets, b)
	}
	sort.Strings(bets)
	f.log.Printf("%s: hämtar metadata för %d beteckningar", rm, len(bets))

	for _, bet := range bets {
		dokID, ok := betDok[bet]
		if !ok {
			// Ingen betänkande (t.ex. statsministeromröstning): titeln från voteringen.
			for _, v := range behov[bet] {
				b, err := f.c.Get(ctx, "/votering/"+v.ID+"/json", nil, maxVotering)
				if err != nil {
					return err
				}
				d, err := parseVoteringDok(b)
				if errors.Is(err, errTomVotering) && tolerant && v.Datum != "" {
					// Äldre arkivvoteringar saknar dokument hos riksdagen.
					v.Titel = fmt.Sprintf("Votering %s:%s punkt %d", rm, v.Beteckning, v.Punkt)
					continue
				}
				if err != nil {
					return fmt.Errorf("votering %s: %w", v.ID, err)
				}
				if v.Titel, err = checkText("titel", d.Titel, maxRubrik, true); err != nil {
					return fmt.Errorf("votering %s: %w", v.ID, err)
				}
				if v.Datum == "" {
					if v.Datum, err = checkDatum(d.Datum); err != nil {
						return fmt.Errorf("votering %s: %w", v.ID, err)
					}
				}
			}
			continue
		}
		info, err := f.dokumentstatus(ctx, dokID)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", bet, dokID, err)
		}
		for _, v := range behov[bet] {
			v.DokID, v.Titel = info.dokID, info.titel
			if p, ok := info.punkter[v.Punkt]; ok {
				v.Rubrik, v.Forslag = p.rubrik, p.forslag
			}
		}
	}
	return nil
}

// betankanden ger beteckning -> dok_id för riksmötets betänkanden.
// Sidorna byggs från vår egen bas-URL; @nasta_sida i svaret följs inte.
func (f *Fetcher) betankanden(ctx context.Context, rm Riksmote) (map[string]string, error) {
	out := map[string]string{}
	for sida, sidor := 1, 1; sida <= sidor; sida++ {
		q := url.Values{"rm": {rm.String()}, "doktyp": {"bet"}, "utformat": {"json"}, "sz": {"200"}, "p": {strconv.Itoa(sida)}}
		b, err := f.c.Get(ctx, "/dokumentlista/", q, maxDoklista)
		if err != nil {
			return nil, err
		}
		docs, n, err := parseDokumentlista(b)
		if err != nil {
			return nil, err
		}
		sidor = n
		for _, d := range docs {
			bet, err := checkBet(d.Beteckning)
			if err != nil {
				return nil, err
			}
			id, err := checkDokID(d.DokID)
			if err != nil {
				return nil, err
			}
			// Stora betänkanden delas i delar ("…d2", "…d3"); huvuddokumentet
			// är det utan delsuffix och bär utskottets förslag.
			if reDel.MatchString(id) {
				continue
			}
			if prev, ok := out[bet]; ok && prev != id {
				return nil, fmt.Errorf("beteckning %s har två huvuddokument: %s och %s", bet, prev, id)
			}
			out[bet] = id
		}
	}
	return out, nil
}

func (f *Fetcher) dokumentstatus(ctx context.Context, dokID string) (betInfo, error) {
	b, err := f.c.Get(ctx, "/dokumentstatus/"+dokID+".json", nil, maxDokstatus)
	if err != nil {
		return betInfo{}, err
	}
	titel, punkter, err := parseDokumentstatus(b)
	if err != nil {
		return betInfo{}, err
	}
	info := betInfo{dokID: dokID, punkter: map[int]punktInfo{}}
	if info.titel, err = checkText("titel", titel, maxRubrik, true); err != nil {
		return info, err
	}
	for _, p := range punkter {
		n, err := checkPunkt(p.Punkt)
		if err != nil {
			return info, err
		}
		var pi punktInfo
		if pi.rubrik, err = checkText("rubrik", p.Rubrik, maxRubrik, false); err != nil {
			return info, err
		}
		if pi.forslag, err = cleanHTMLText("forslag", p.Forslag, maxForslag); err != nil {
			return info, err
		}
		info.punkter[n] = pi
	}
	return info, nil
}

// ---- ledamöter och partier ----

func validPerson(p plPerson) (Ledamot, error) {
	var l Ledamot
	var err error
	if l.ID, err = checkIID(p.IntressentID); err != nil {
		return l, err
	}
	if l.Fornamn, err = checkText("tilltalsnamn", p.Tilltalsnamn, maxNamn, true); err != nil {
		return l, err
	}
	if l.Efternamn, err = checkText("efternamn", p.Efternamn, maxNamn, true); err != nil {
		return l, err
	}
	l.Namn = l.Fornamn + " " + l.Efternamn
	parti := p.Parti
	if strings.TrimSpace(parti) == "" {
		parti = "-"
	}
	if l.Parti, err = checkParti(parti); err != nil {
		return l, err
	}
	if l.Valkrets, err = checkText("valkrets", p.Valkrets, maxNamn, false); err != nil {
		return l, err
	}
	if l.Status, err = checkText("status", p.Status, maxNamn, true); err != nil {
		return l, err
	}
	l.Tjanstgor = tjanstgorande(l.Status)
	return l, nil
}

func tjanstgorande(status string) bool {
	return strings.Contains(strings.ToLower(status), "tjänstgörande")
}

// ledamoter slår ihop befintlig fil med aktuell personlista och slår upp
// ledamöter som röstat men inte längre tjänstgör. Ingen tas bort: en
// publicerad sida får inte försvinna.
func (f *Fetcher) ledamoter(ctx context.Context, existing []Ledamot, needIID map[string]bool) ([]Ledamot, error) {
	f.log.Printf("hämtar personlista")
	b, err := f.c.Get(ctx, "/personlista/", url.Values{"utformat": {"json"}}, maxPersonlista)
	if err != nil {
		return nil, err
	}
	pers, err := parsePersonlista(b)
	if err != nil {
		return nil, err
	}
	if len(pers) < f.minPersoner || len(pers) > f.maxPersoner {
		return nil, fmt.Errorf("personlista: %d tjänstgörande är orimligt", len(pers))
	}

	byID := map[string]Ledamot{}
	for _, l := range existing {
		byID[l.ID] = l
	}
	fresh := map[string]Ledamot{}
	for _, p := range pers {
		l, err := validPerson(p)
		if err != nil {
			return nil, fmt.Errorf("personlista: %w", err)
		}
		fresh[l.ID] = l
	}

	// Slå upp de som röstat eller tidigare var tjänstgörande men inte finns i listan.
	var lookup []string
	for id := range needIID {
		if _, ok := fresh[id]; ok {
			continue
		}
		if e, ok := byID[id]; ok && !tjanstgorande(e.Status) {
			continue // avgången ledamot, redan känd
		}
		lookup = append(lookup, id)
	}
	for id, e := range byID {
		if _, ok := fresh[id]; !ok && !needIID[id] && tjanstgorande(e.Status) {
			lookup = append(lookup, id)
		}
	}
	sort.Strings(lookup)
	if len(lookup) > 0 {
		f.log.Printf("slår upp %d ledamöter som inte tjänstgör", len(lookup))
	}
	for _, id := range lookup {
		b, err := f.c.Get(ctx, "/personlista/", url.Values{"iid": {id}, "utformat": {"json"}}, maxPerson)
		if err != nil {
			return nil, err
		}
		ps, err := parsePersonlista(b)
		if err != nil {
			return nil, err
		}
		if len(ps) != 1 || ps[0].IntressentID != id {
			return nil, fmt.Errorf("personlista iid=%s: väntade exakt en träff, fick %d", id, len(ps))
		}
		l, err := validPerson(ps[0])
		if err != nil {
			return nil, fmt.Errorf("personlista iid=%s: %w", id, err)
		}
		fresh[id] = l
	}

	// Slugs är stabila: en ledamot som redan har en slug behåller den.
	taken := map[string]string{}
	for _, e := range existing {
		taken[e.Slug] = e.ID
	}
	ids := make([]string, 0, len(fresh))
	for id := range fresh {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		l := fresh[id]
		if e, ok := byID[id]; ok {
			l.Slug = e.Slug
		} else {
			l.Slug = newSlug(l, taken)
			taken[l.Slug] = id
		}
		byID[id] = l
	}

	out := make([]Ledamot, 0, len(byID))
	for _, l := range byID {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

func newSlug(l Ledamot, taken map[string]string) string {
	base := slugify(l.Namn)
	if base == "" {
		base = "ledamot"
	}
	if _, ok := taken[base]; !ok {
		return base
	}
	if vk := slugify(l.Valkrets); vk != "" {
		if s := base + "-" + vk; taken[s] == "" {
			return s
		}
	}
	for n := 2; ; n++ {
		if s := fmt.Sprintf("%s-%d", base, n); taken[s] == "" {
			return s
		}
	}
}

func (f *Fetcher) planLedamoterOchPartier(ledamoter []Ledamot, partierSedda map[string]bool) error {
	var oldPartier []Parti
	if _, err := readJSON(f.data("partier.json"), &oldPartier); err != nil {
		return err
	}
	koder := map[string]bool{}
	for _, p := range oldPartier {
		koder[p.Kod] = true
	}
	for k := range partierSedda {
		koder[k] = true
	}
	for _, l := range ledamoter {
		koder[l.Parti] = true
	}
	partier := make([]Parti, 0, len(koder))
	for k := range koder {
		info, ok := partiTabell[k]
		if !ok {
			return fmt.Errorf("partikod %q saknas i partier.go", k)
		}
		partier = append(partier, Parti{Kod: k, Namn: info.Namn, Slug: info.Slug})
	}
	sort.Slice(partier, func(i, j int) bool { return partier[i].Kod < partier[j].Kod })

	if err := f.put(f.data("ledamoter.json"), ledamoter); err != nil {
		return err
	}
	if err := f.put(f.data("partier.json"), partier); err != nil {
		return err
	}
	for _, l := range ledamoter {
		f.putRaw(filepath.Join(f.root, "_ledamoter", l.Slug+".md"), ledamotStub(l))
	}
	for _, p := range partier {
		f.putRaw(filepath.Join(f.root, "_partier", p.Slug+".md"), partiStub(p))
	}
	f.log.Printf("%d ledamöter, %d partier", len(ledamoter), len(partier))
	return nil
}

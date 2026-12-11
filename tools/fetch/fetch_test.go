package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRiksdag serverar sparade, avidentifierade svar från riksdagens API
// (testdata/). Allt som inte finns där ger 404.
type fakeRiksdag struct {
	t        *testing.T
	mu       sync.Mutex
	requests map[string]int
	override map[string][]byte // sökväg -> svar, för feltester
}

func (s *fakeRiksdag) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests[r.URL.Path]++
	s.mu.Unlock()
	if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "Fallfrukt-hamtning/") {
		s.t.Errorf("fel User-Agent %q", ua)
	}
	if b, ok := s.override[r.URL.Path]; ok {
		w.Write(b)
		return
	}
	q := r.URL.Query()
	var file string
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, "/dataset/votering/"):
		file = strings.TrimPrefix(p, "/dataset/votering/")
	case p == "/dokumentlista/":
		if q.Get("rm") != "2025/26" || q.Get("doktyp") != "bet" {
			s.t.Errorf("dokumentlista: oväntad fråga %s", r.URL.RawQuery)
		}
		file = "dokumentlista-p" + q.Get("p") + ".json"
	case strings.HasPrefix(p, "/dokumentstatus/"):
		file = "dokumentstatus-" + strings.TrimPrefix(p, "/dokumentstatus/")
	case strings.HasPrefix(p, "/votering/") && strings.HasSuffix(p, "/json"):
		file = "votering-" + strings.TrimSuffix(strings.TrimPrefix(p, "/votering/"), "/json") + ".json"
	case p == "/personlista/" && q.Get("iid") != "":
		file = "personlista-iid-" + q.Get("iid") + ".json"
	case p == "/personlista/":
		file = "personlista.json"
	}
	b, err := os.ReadFile(filepath.Join("testdata", filepath.Base(file)))
	if file == "" || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Write(b)
}

func (s *fakeRiksdag) count(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for p, c := range s.requests {
		if strings.HasPrefix(p, prefix) {
			n += c
		}
	}
	return n
}

func newTestFetcher(t *testing.T, root string) (*Fetcher, *fakeRiksdag) {
	t.Helper()
	fake := &fakeRiksdag{t: t, requests: map[string]int{}, override: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return &Fetcher{c: c, root: root, log: log.New(io.Discard, "", 0), minPersoner: 1, maxPersoner: 450}, fake
}

const rm2526 = Riksmote(2025)

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRunMotSparadeSvar(t *testing.T) {
	root := t.TempDir()
	f, fake := newTestFetcher(t, root)
	if err := f.Run(context.Background(), []Riksmote{rm2526}); err != nil {
		t.Fatal(err)
	}

	// Voteringar
	var vf VoteringFil
	mustReadJSON(t, filepath.Join(root, "_data/voteringar/202526.json"), &vf)
	if vf.RM != "2025/26" || len(vf.Voteringar) != 2 {
		t.Fatalf("väntade 2 voteringar för 2025/26, fick %+v", vf)
	}
	juu := vf.Voteringar[0]
	if juu.ID != "00178723-112D-4742-8BE9-B606161A44DF" || juu.Beteckning != "JuU22" || juu.Punkt != 2 || juu.Datum != "2026-01-28" {
		t.Errorf("JuU22 fel: %+v", juu)
	}
	if juu.Rubrik != "Registerkontroller" || juu.Titel != "Utökade registerkontroller vid anställning i kommun" || juu.DokID != "HD01JuU22" {
		t.Errorf("JuU22 metadata fel: rubrik=%q titel=%q dok=%q", juu.Rubrik, juu.Titel, juu.DokID)
	}
	if !strings.HasPrefix(juu.Forslag, "Riksdagen avslår motionerna\n") || strings.ContainsAny(juu.Forslag, "<>&") {
		t.Errorf("förslaget ska vara ren text, fick %q", juu.Forslag)
	}
	sum := juu.Totalt.Ja + juu.Totalt.Nej + juu.Totalt.Avstar + juu.Totalt.Franvarande
	if sum != 5 {
		t.Errorf("JuU22 totalt %d röster, väntade 5", sum)
	}
	sp := vf.Voteringar[1] // statsministeromröstning: datum saknas i bulkfilen
	if sp.Datum != "2026-03-11" || !strings.HasPrefix(sp.Titel, "Omröstning") || sp.DokID != "" {
		t.Errorf("specialvotering fel: %+v", sp)
	}

	// Röstlängder: en fil per ledamot, nyckel = votering_id
	var r map[string]string
	mustReadJSON(t, filepath.Join(root, "_data/roster/202526/0229760896014.json"), &r)
	if r["00178723-112D-4742-8BE9-B606161A44DF"] != "Nej" {
		t.Errorf("Anders W Jonsson röstade Nej i JuU22, fick %v", r)
	}

	// Ledamöter: avgången ledamot slås upp och märks som tidigare
	var led []Ledamot
	mustReadJSON(t, filepath.Join(root, "_data/ledamoter.json"), &led)
	if len(led) != 5 {
		t.Fatalf("väntade 5 ledamöter, fick %d", len(led))
	}
	var awj *Ledamot
	for i := range led {
		if led[i].ID == "0229760896014" {
			awj = &led[i]
		}
		if i > 0 && led[i-1].Slug >= led[i].Slug {
			t.Errorf("ledamoter.json ska vara sorterad på slug")
		}
	}
	if awj == nil || awj.Slug != "anders-w-jonsson" || awj.Status != "Tidigare riksdagsledamot" || awj.Parti != "C" {
		t.Errorf("Anders W Jonsson fel: %+v", awj)
	}
	stub, _ := os.ReadFile(filepath.Join(root, "_ledamoter/anders-w-jonsson.md"))
	if string(stub) != "---\nledamot_id: \"0229760896014\"\n"+
		"title: \"Anders W Jonsson (C) – röster och granskningar\"\n"+
		"description: \"Hur Anders W Jonsson (C, Gävleborgs län) har röstat i riksdagen: ja, nej, avstår och frånvaro per riksmöte, och hur ofta i linje med partiet.\"\n"+
		"seo:\n  name: \"Anders W Jonsson\"\n"+
		"permalink: /ledamot/anders-w-jonsson/\n---\n" {
		t.Errorf("stubbe fel: %q", stub)
	}
	if _, err := os.Stat(filepath.Join(root, "_partier/centerpartiet.md")); err != nil {
		t.Error(err)
	}

	// Del 2-dokumentet (HD01KU20d2) på sida 2 ska inte ge konflikt, och
	// @nasta_sida (evil.invalid) ska aldrig följas: sida 2 hämtas från vår bas.
	if n := fake.count("/dokumentlista/"); n != 2 {
		t.Errorf("väntade 2 sidor dokumentlista, fick %d", n)
	}
}

func TestAndraKorningenGerIngenDiff(t *testing.T) {
	root := t.TempDir()
	f, fake := newTestFetcher(t, root)
	if err := f.Run(context.Background(), []Riksmote{rm2526}); err != nil {
		t.Fatal(err)
	}
	före := snapshot(t, root)
	meta := fake.count("/dokument") + fake.count("/votering/") + fake.count("/personlista/")

	f2, fake2 := newTestFetcher(t, root)
	if err := f2.Run(context.Background(), []Riksmote{rm2526}); err != nil {
		t.Fatal(err)
	}
	efter := snapshot(t, root)
	if len(före) != len(efter) {
		t.Fatalf("antal filer ändrades: %d -> %d", len(före), len(efter))
	}
	for p, b := range före {
		if efter[p] != b {
			t.Errorf("%s ändrades vid andra körningen", p)
		}
	}
	// Andra körningen återanvänder metadata och känd avgången ledamot:
	// bara bulkfilen och personlistan hämtas.
	if n := fake2.count("/dokument") + fake2.count("/votering/"); n != 0 {
		t.Errorf("andra körningen gjorde %d metadataanrop, väntade 0", n)
	}
	if n := fake2.count("/personlista/"); n != 1 {
		t.Errorf("andra körningen gjorde %d personlisteanrop, väntade 1", n)
	}
	if meta == 0 {
		t.Error("första körningen borde ha hämtat metadata")
	}
}

func TestSlugBehallsVidNamnbyte(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "_data"), 0o755)
	gammal := []Ledamot{{ID: "0229760896014", Slug: "anders-jonsson", Namn: "Anders Jonsson", Fornamn: "Anders", Efternamn: "Jonsson", Parti: "C", Status: "Tidigare riksdagsledamot"}}
	b, _ := marshalStable(gammal)
	os.WriteFile(filepath.Join(root, "_data/ledamoter.json"), b, 0o644)

	f, fake := newTestFetcher(t, root)
	if err := f.Run(context.Background(), []Riksmote{rm2526}); err != nil {
		t.Fatal(err)
	}
	var led []Ledamot
	mustReadJSON(t, filepath.Join(root, "_data/ledamoter.json"), &led)
	for _, l := range led {
		if l.ID == "0229760896014" && l.Slug != "anders-jonsson" {
			t.Errorf("publicerad slug får inte ändras: fick %q", l.Slug)
		}
	}
	if n := fake.count("/personlista/"); n != 1 {
		t.Errorf("känd tidigare ledamot ska inte slås upp igen (%d anrop)", n)
	}
}

func TestOgiltigDataAvbryterUtanAttSkriva(t *testing.T) {
	fall := map[string]string{
		"okänd röst":    `"2025/26","JuU22","00178723-112D-4742-8BE9-B606161A44DF","2","X","014744660015","S","Stockholms län","Kanske","sakfrågan","7","-","0","2026-01-28"`,
		"okänt parti":   `"2025/26","JuU22","00178723-112D-4742-8BE9-B606161A44DF","2","X","014744660015","PP","Stockholms län","Ja","sakfrågan","7","-","0","2026-01-28"`,
		"fel riksmöte":  `"2024/25","JuU22","00178723-112D-4742-8BE9-B606161A44DF","2","X","014744660015","S","Stockholms län","Ja","sakfrågan","7","-","0","2026-01-28"`,
		"skript i id":   `"2025/26","JuU22","<script>","2","X","014744660015","S","Stockholms län","Ja","sakfrågan","7","-","0","2026-01-28"`,
		"fel kolumner":  `"2025/26","JuU22","00178723-112D-4742-8BE9-B606161A44DF","2"`,
		"trasigt datum": `"2025/26","JuU22","00178723-112D-4742-8BE9-B606161A44DF","2","X","014744660015","S","Stockholms län","Ja","sakfrågan","7","-","0","28/1 2026"`,
	}
	for namn, rad := range fall {
		t.Run(namn, func(t *testing.T) {
			root := t.TempDir()
			f, fake := newTestFetcher(t, root)
			fake.override["/dataset/votering/votering-202526.csv.zip"] = zipCSV(t, rad+"\r\n")
			if err := f.Run(context.Background(), []Riksmote{rm2526}); err == nil {
				t.Fatal("väntade fel")
			}
			if s := snapshot(t, root); len(s) != 0 {
				t.Errorf("inga filer får skrivas vid fel, fick %d", len(s))
			}
		})
	}
}

func TestOvantadJSONAvbryter(t *testing.T) {
	fall := map[string]string{
		"tal i stället för text": `{"personlista":{"@hits":"1","person":{"intressent_id":12345,"tilltalsnamn":"A","efternamn":"B","parti":"S","status":"x"}}}`,
		"fel rot":                `{"något":{}}`,
		"styrtecken i namn":      `{"personlista":{"@hits":"1","person":{"intressent_id":"1","tilltalsnamn":"A\u0007","efternamn":"B","parti":"S","status":"x"}}}`,
		"html i namn":            `{"personlista":{"@hits":"1","person":{"intressent_id":"1","tilltalsnamn":"` + strings.Repeat("A", 101) + `","efternamn":"B","parti":"S","status":"x"}}}`,
	}
	for namn, body := range fall {
		t.Run(namn, func(t *testing.T) {
			root := t.TempDir()
			f, fake := newTestFetcher(t, root)
			fake.override["/personlista/"] = []byte(body)
			if err := f.Run(context.Background(), []Riksmote{rm2526}); err == nil {
				t.Fatal("väntade fel")
			}
			if s := snapshot(t, root); len(s) != 0 {
				t.Errorf("inga filer får skrivas vid fel, fick %d", len(s))
			}
		})
	}
}

func TestSaknadBulkfilGerTomtRiksmote(t *testing.T) {
	root := t.TempDir()
	f, _ := newTestFetcher(t, root)
	if err := f.Run(context.Background(), []Riksmote{Riksmote(2030)}); err != nil {
		t.Fatal(err)
	}
	var vf VoteringFil
	mustReadJSON(t, filepath.Join(root, "_data/voteringar/203031.json"), &vf)
	if vf.RM != "2030/31" || len(vf.Voteringar) != 0 {
		t.Errorf("väntade tom lista, fick %+v", vf)
	}
}

func TestClientBegransarSvarsstorlek(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 2048))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, 0, time.Second)
	if _, err := c.Get(context.Background(), "/", nil, 1024); err == nil {
		t.Fatal("väntade fel för för stort svar")
	}
	if b, err := c.Get(context.Background(), "/", nil, 4096); err != nil || len(b) != 2048 {
		t.Fatalf("fick %d byte, %v", len(b), err)
	}
}

func TestClientTimeoutOchOmforsok(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, 0, time.Second)
	if b, err := c.Get(context.Background(), "/", nil, 10); err != nil || string(b) != "ok" {
		t.Fatalf("väntade ok efter omförsök, fick %q %v", b, err)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer slow.Close()
	c2, _ := NewClient(slow.URL, 0, 50*time.Millisecond)
	c2.retries = 0
	if _, err := c2.Get(context.Background(), "/", nil, 10); err == nil {
		t.Fatal("väntade timeout")
	}
}

func TestClientAnropstakt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, 40*time.Millisecond, time.Second)
	start := time.Now()
	for i := 0; i < 4; i++ {
		if _, err := c.Get(context.Background(), "/", nil, 10); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 120*time.Millisecond {
		t.Errorf("4 anrop på %v, väntade minst 120ms", d)
	}
}

func TestGammaltFormatMedRubrikrad(t *testing.T) {
	csv := "\xef\xbb\xbfrm,beteckning,punkt,votering_id,namn,intressent_id,parti,valkrets,rost,avser,banknummer,kon,fodd,datum\r\n" +
		`"199394","JuU1","5","JuU01M5H","Lindkvist Oskar","?","s","1","Ja","","1","M","?","1993-10-20"` + "\r\n" +
		`"199394","JuU1","5","JuU01M5H","Werner Lars","?","nyd","1","Frånvarande","","2","M","?","1993-10-20"` + "\r\n"
	rader, err := parseBulkCSV([]byte(csv), Riksmote(1993))
	if err != nil {
		t.Fatal(err)
	}
	if len(rader) != 2 || rader[0].VotID != "JuU01M5H" || rader[0].Punkt != 5 || rader[0].Parti != "S" || rader[1].Parti != "NYD" || rader[0].IID != "" {
		t.Errorf("fel tolkning: %+v", rader)
	}
	vots, roster, err := aggregate(rader)
	if err != nil {
		t.Fatal(err)
	}
	if len(roster) != 0 || vots["JuU01M5H"].Utfall["S"].Ja != 1 {
		t.Errorf("utan intressent_id ska bara partiutfall räknas: %+v %+v", vots, roster)
	}
}

func TestOneOrMany(t *testing.T) {
	for in, want := range map[string]int{`null`: 0, `""`: 0, `{"punkt":"1"}`: 1, `[{"punkt":"1"},{"punkt":"2"}]`: 2} {
		var o oneOrMany[dsForslag]
		if err := json.Unmarshal([]byte(in), &o); err != nil || len(o) != want {
			t.Errorf("%s: fick %d, %v", in, len(o), err)
		}
	}
	var o oneOrMany[dsForslag]
	if err := json.Unmarshal([]byte(`42`), &o); err == nil {
		t.Error("tal ska ge fel")
	}
}

func TestRiksmote(t *testing.T) {
	for in, want := range map[string]string{"2025/26": "2025/26", "202526": "2025/26", "1999/2000": "1999/2000", "19992000": "1999/2000", "1993/94": "1993/94"} {
		rm, err := ParseRiksmote(in)
		if err != nil || rm.String() != want {
			t.Errorf("%s: fick %v %v", in, rm, err)
		}
	}
	for _, bad := range []string{"2025/27", "2025", "25/26", "2025-26", "../etc"} {
		if _, err := ParseRiksmote(bad); err == nil {
			t.Errorf("%s ska ge fel", bad)
		}
	}
	if got := CurrentRiksmote(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)); got.String() != "2026/27" {
		t.Errorf("december 2026: %v", got)
	}
	if got := CurrentRiksmote(time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)); got.String() != "2026/27" {
		t.Errorf("juni 2027: %v", got)
	}
	if Riksmote(1999).Compact() != "19992000" {
		t.Error("1999/2000 kompakt")
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Anders W Jonsson":            "anders-w-jonsson",
		"Åsa Öberg-Ängström":          "asa-oberg-angstrom",
		"José Müller":                 "jose-muller",
		"  <script>alert(1)</script>": "script-alert-1-script",
	} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, väntade %q", in, got, want)
		}
	}
	taken := map[string]string{"anna-andersson": "1"}
	l := Ledamot{Namn: "Anna Andersson", Valkrets: "Skåne läns västra"}
	if s := newSlug(l, taken); s != "anna-andersson-skane-lans-vastra" {
		t.Errorf("krock: %q", s)
	}
}

func TestCleanHTMLText(t *testing.T) {
	got, err := cleanHTMLText("f", "Riksdagen avsl&aring;r <b>motion</b><br/>\n\n2026/27:9 av X (V).<BR/><BR/>", 1000)
	if err != nil || got != "Riksdagen avslår motion\n\n2026/27:9 av X (V)." {
		t.Errorf("fick %q %v", got, err)
	}
}

func mustReadJSON(t *testing.T, path string, v any) {
	t.Helper()
	ok, err := readJSON(path, v)
	if err != nil || !ok {
		t.Fatalf("%s: %v (finns: %v)", path, err, ok)
	}
}

func zipCSV(t *testing.T, csv string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("votering-202526.csv")
	w.Write([]byte(csv))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStatistik(t *testing.T) {
	r := func(vot, iid, parti, rost string) rostRad {
		return rostRad{VotID: vot, IID: iid, Parti: parti, Rost: rost}
	}
	rader := []rostRad{
		// V1: S linje Ja (2 mot 1), M enigt Nej
		r("V1", "1", "S", "Ja"), r("V1", "2", "S", "Ja"), r("V1", "3", "S", "Nej"), r("V1", "4", "M", "Nej"), r("V1", "5", "-", "Ja"),
		// V2: S oavgjort (1 Ja, 1 Nej) => ingen linje; 3 frånvarande; M Avstår
		r("V2", "1", "S", "Ja"), r("V2", "2", "S", "Nej"), r("V2", "3", "S", "Frånvarande"), r("V2", "4", "M", "Avstår"), r("V2", "5", "-", "Nej"),
	}
	vots := map[string]*Votering{"V1": {Datum: "2026-01-01"}, "V2": {Datum: "2026-02-01"}}
	s := computeStatistik(rm2526, rader, vots)

	l3 := s.Ledamoter["3"]
	if l3.ILinje != 0 || l3.Jamforbara != 1 || l3.AndelLinje != "0,0" || l3.Roster.Franvarande != 1 || l3.Roster.Totalt != 2 {
		t.Errorf("ledamot 3: %+v (frånvaro får inte räknas som avvikelse)", l3)
	}
	if l1 := s.Ledamoter["1"]; l1.ILinje != 1 || l1.Jamforbara != 1 || l1.AndelLinje != "100,0" || l1.Procent.Ja != "100,0" {
		t.Errorf("ledamot 1: %+v", l1)
	}
	if l5 := s.Ledamoter["5"]; l5.Jamforbara != 0 || l5.AndelLinje != "" || l5.Parti != "-" {
		t.Errorf("partilös ska sakna partilinje: %+v", l5)
	}
	sp := s.Partier["S"]
	if sp.Ledamoter != 3 || sp.Voteringar != 2 || sp.Enig != 0 || sp.Jamforbara != 3 || sp.ILinje != 2 || sp.AndelLinje != "66,7" {
		t.Errorf("parti S: %+v", sp)
	}
	if mp := s.Partier["M"]; mp.Enig != 2 || mp.AndelEnig != "100,0" {
		t.Errorf("parti M: %+v", mp)
	}
	if _, ok := s.Partier["-"]; ok {
		t.Error("partilösa ska inte ha partistatistik")
	}
}

func TestPct(t *testing.T) {
	for _, c := range []struct {
		n, d int
		want string
	}{{1, 3, "33,3"}, {2, 3, "66,7"}, {0, 5, "0,0"}, {5, 5, "100,0"}, {1, 0, ""}, {1, 8, "12,5"}} {
		if got := pct(c.n, c.d); got != c.want {
			t.Errorf("pct(%d,%d)=%q, väntade %q", c.n, c.d, got, c.want)
		}
	}
}

func TestArkivHamtarRefereradeVoteringar(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "_granskningar"), 0o755)
	os.WriteFile(filepath.Join(root, "_granskningar/test.md"), []byte(`---
title: Test
subjekt: { typ: ledamot, id: "0229760896014" }
handlingar:
  - typ: votering
    votering_id: 00178723-112d-4742-8be9-b606161a44df   # gemener ska normaliseras
    rost: Nej
---
Brödtext med votering_id: SKA-INTE-LASAS
`), 0o644)

	f, fake := newTestFetcher(t, root)
	// Riksmötet 2030/31 saknas: arkivet måste hämta 2025/26-voteringen själv.
	if err := f.Run(context.Background(), []Riksmote{Riksmote(2030)}); err != nil {
		t.Fatal(err)
	}
	var a ArkivFil
	mustReadJSON(t, filepath.Join(root, "_data/voteringsarkiv.json"), &a)
	if len(a.Voteringar) != 1 {
		t.Fatalf("väntade 1 arkivvotering, fick %d", len(a.Voteringar))
	}
	v := a.Voteringar[0]
	if v.ID != "00178723-112D-4742-8BE9-B606161A44DF" || v.RM != "2025/26" || v.Rubrik != "Registerkontroller" || v.Roster["0229760896014"] != "Nej" {
		t.Errorf("arkivvotering fel: %+v", v)
	}
	// Subjektet finns inte i personlistan och ska slås upp.
	var led []Ledamot
	mustReadJSON(t, filepath.Join(root, "_data/ledamoter.json"), &led)
	found := false
	for _, l := range led {
		found = found || l.ID == "0229760896014"
	}
	if !found {
		t.Error("granskningens subjekt ska finnas i ledamoter.json")
	}

	// Andra körningen: inget nytt hämtas för arkivet och inget ändras.
	före := snapshot(t, root)
	f2, fake2 := newTestFetcher(t, root)
	if err := f2.Run(context.Background(), []Riksmote{Riksmote(2030)}); err != nil {
		t.Fatal(err)
	}
	if n := fake2.count("/dataset/votering/votering-202526") + fake2.count("/votering/"); n != 0 {
		t.Errorf("arkivet hämtades igen (%d anrop)", n)
	}
	for p, b := range snapshot(t, root) {
		if före[p] != b {
			t.Errorf("%s ändrades", p)
		}
	}
	_ = fake

	// När granskningen inte längre pekar på voteringen försvinner den ur arkivet.
	os.WriteFile(filepath.Join(root, "_granskningar/test.md"), []byte("---\ntitle: Test\n---\n"), 0o644)
	f3, _ := newTestFetcher(t, root)
	if err := f3.Run(context.Background(), []Riksmote{Riksmote(2030)}); err != nil {
		t.Fatal(err)
	}
	mustReadJSON(t, filepath.Join(root, "_data/voteringsarkiv.json"), &a)
	if len(a.Voteringar) != 0 {
		t.Errorf("orefererad votering ska tas bort ur arkivet")
	}
}

func TestArkivHoppasOverKandaVoteringar(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "_fragor"), 0o755)
	os.WriteFile(filepath.Join(root, "_fragor/x.md"), []byte("---\nvoteringar:\n  - { votering_id: 00178723-112D-4742-8BE9-B606161A44DF }\n---\n"), 0o644)
	f, fake := newTestFetcher(t, root)
	if err := f.Run(context.Background(), []Riksmote{rm2526}); err != nil {
		t.Fatal(err)
	}
	var a ArkivFil
	mustReadJSON(t, filepath.Join(root, "_data/voteringsarkiv.json"), &a)
	if len(a.Voteringar) != 0 || fake.count("/dataset/") != 1 {
		t.Errorf("votering i hämtat riksmöte ska inte arkiveras (%d, %d bulkanrop)", len(a.Voteringar), fake.count("/dataset/"))
	}
}

func TestParseRef(t *testing.T) {
	r, err := parseRef("1995/96:JuU01M5H")
	if err != nil || r.ID != "JuU01M5H" || r.RM.String() != "1995/96" {
		t.Errorf("fick %+v %v", r, err)
	}
	if _, err := parseRef("../../etc/passwd"); err == nil {
		t.Error("ogiltigt id ska ge fel")
	}
	if _, err := parseRef("1995/97:JuU01M5H"); err == nil {
		t.Error("ogiltigt riksmöte ska ge fel")
	}
}

func TestParseVoteringlista(t *testing.T) {
	b := []byte(`{"voteringlista":{"votering":[
	 {"rm":"2015/16","beteckning":"0420-1","punkt":"0","votering_id":"4c6581ed-3142-4433-8dbc-1912d01b04d3","intressent_id":"014744660015","parti":"S","rost":"Ja","avser":"frågan"},
	 {"rm":"2015/16","beteckning":"0420-1","punkt":"0","votering_id":"4C6581ED-3142-4433-8DBC-1912D01B04D3","intressent_id":"0229760896014","parti":"C","rost":"Nej","avser":"frågan"}]}}`)
	rader, err := parseVoteringlista(b, Riksmote(2015), "2016-04-20")
	if err != nil || len(rader) != 2 || rader[0].VotID != "4C6581ED-3142-4433-8DBC-1912D01B04D3" || rader[1].Datum != "2016-04-20" {
		t.Fatalf("fick %+v %v", rader, err)
	}
	if _, err := parseVoteringlista([]byte(`{"voteringlista":{"votering":{"rm":"2015/16","beteckning":"x","punkt":"0","votering_id":"A","intressent_id":"1","parti":"S","rost":"Kanske","avser":""}}}`), Riksmote(2015), "2016-04-20"); err == nil {
		t.Error("ogiltig röst ska ge fel")
	}
}

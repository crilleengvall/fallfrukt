package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// oneOrMany hanterar att riksdagens JSON ger ett objekt i stället för en
// lista när det bara finns en träff, och null när det inte finns någon.
type oneOrMany[T any] []T

func (o *oneOrMany[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case bytes.Equal(b, []byte("null")), bytes.Equal(b, []byte(`""`)):
		*o = nil
		return nil
	case len(b) > 0 && b[0] == '{':
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*o = []T{v}
		return nil
	case len(b) > 0 && b[0] == '[':
		var v []T
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*o = v
		return nil
	}
	return fmt.Errorf("väntade objekt eller lista, fick %.20q", b)
}

// ---- personlista ----

type plPerson struct {
	IntressentID string `json:"intressent_id"`
	Tilltalsnamn string `json:"tilltalsnamn"`
	Efternamn    string `json:"efternamn"`
	Parti        string `json:"parti"`
	Valkrets     string `json:"valkrets"`
	Status       string `json:"status"`
}

type plResp struct {
	Personlista *struct {
		Hits   string              `json:"@hits"`
		Person oneOrMany[plPerson] `json:"person"`
	} `json:"personlista"`
}

func parsePersonlista(b []byte) ([]plPerson, error) {
	var r plResp
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("personlista: %w", err)
	}
	if r.Personlista == nil {
		return nil, errors.New("personlista: saknar rotelementet personlista")
	}
	return r.Personlista.Person, nil
}

// ---- dokumentlista ----

type dlDok struct {
	DokID      string `json:"dok_id"`
	Beteckning string `json:"beteckning"`
	Titel      string `json:"titel"`
	Doktyp     string `json:"doktyp"`
}

type dlResp struct {
	Dokumentlista *struct {
		Sidor    string           `json:"@sidor"`
		Sida     string           `json:"@sida"`
		Dokument oneOrMany[dlDok] `json:"dokument"`
	} `json:"dokumentlista"`
}

func parseDokumentlista(b []byte) (docs []dlDok, sidor int, err error) {
	var r dlResp
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, 0, fmt.Errorf("dokumentlista: %w", err)
	}
	if r.Dokumentlista == nil {
		return nil, 0, errors.New("dokumentlista: saknar rotelementet dokumentlista")
	}
	if _, err := fmt.Sscanf(r.Dokumentlista.Sidor, "%d", &sidor); err != nil || sidor < 0 || sidor > 100 {
		return nil, 0, fmt.Errorf("dokumentlista: orimligt antal sidor %q", r.Dokumentlista.Sidor)
	}
	return r.Dokumentlista.Dokument, sidor, nil
}

// ---- dokumentstatus (betänkande med utskottets förslag per punkt) ----

type dsForslag struct {
	Punkt      string `json:"punkt"`
	Rubrik     string `json:"rubrik"`
	Forslag    string `json:"forslag"`
	Beslutstyp string `json:"beslutstyp"`
}

type dsResp struct {
	Dokumentstatus *struct {
		Dokument *struct {
			DokID string `json:"dok_id"`
			Titel string `json:"titel"`
		} `json:"dokument"`
		Utskottsforslag *struct {
			Forslag oneOrMany[dsForslag] `json:"utskottsforslag"`
		} `json:"dokutskottsforslag"`
	} `json:"dokumentstatus"`
}

func parseDokumentstatus(b []byte) (titel string, punkter []dsForslag, err error) {
	var r dsResp
	if err := json.Unmarshal(b, &r); err != nil {
		return "", nil, fmt.Errorf("dokumentstatus: %w", err)
	}
	if r.Dokumentstatus == nil || r.Dokumentstatus.Dokument == nil {
		return "", nil, errors.New("dokumentstatus: saknar dokument")
	}
	if r.Dokumentstatus.Utskottsforslag != nil {
		punkter = r.Dokumentstatus.Utskottsforslag.Forslag
	}
	return r.Dokumentstatus.Dokument.Titel, punkter, nil
}

// ---- votering/<id> (används bara för voteringar utan betänkande) ----

type votResp struct {
	Votering *struct {
		Dokument *struct {
			Titel      string `json:"titel"`
			Datum      string `json:"datum"`
			RM         string `json:"rm"`
			Beteckning string `json:"beteckning"`
		} `json:"dokument"`
	} `json:"votering"`
}

type voteringDok struct{ Titel, Datum, RM, Beteckning string }

// errTomVotering: API:et svarar 200 med tom kropp för id det inte känner,
// t.ex. voteringar före 2002/03.
var errTomVotering = errors.New("votering: tomt svar från riksdagen")

func parseVoteringDok(b []byte) (voteringDok, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return voteringDok{}, errTomVotering
	}
	var r votResp
	if err := json.Unmarshal(b, &r); err != nil {
		return voteringDok{}, fmt.Errorf("votering: %w", err)
	}
	if r.Votering == nil || r.Votering.Dokument == nil {
		return voteringDok{}, errTomVotering
	}
	d := r.Votering.Dokument
	return voteringDok{d.Titel, d.Datum, d.RM, d.Beteckning}, nil
}

// ---- voteringlista (rader per ledamot; reserv när bulkfilen saknar en votering) ----

type vlRad struct {
	RM           string `json:"rm"`
	Beteckning   string `json:"beteckning"`
	Punkt        string `json:"punkt"`
	VoteringID   string `json:"votering_id"`
	IntressentID string `json:"intressent_id"`
	Parti        string `json:"parti"`
	Rost         string `json:"rost"`
	Avser        string `json:"avser"`
}

type vlResp struct {
	Voteringlista *struct {
		Votering oneOrMany[vlRad] `json:"votering"`
	} `json:"voteringlista"`
}

func parseVoteringlista(b []byte, rm Riksmote, datum string) ([]rostRad, error) {
	var r vlResp
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("voteringlista: %w", err)
	}
	if r.Voteringlista == nil {
		return nil, errors.New("voteringlista: saknar rotelementet")
	}
	col := map[string]int{}
	for i, n := range modernKolumner {
		col[n] = i
	}
	out := make([]rostRad, 0, len(r.Voteringlista.Votering))
	for _, v := range r.Voteringlista.Votering {
		rec := make([]string, len(modernKolumner))
		rec[col["rm"]], rec[col["beteckning"]], rec[col["punkt"]] = v.RM, v.Beteckning, v.Punkt
		rec[col["votering_id"]], rec[col["intressent_id"]], rec[col["parti"]] = v.VoteringID, v.IntressentID, v.Parti
		rec[col["rost"]], rec[col["avser"]], rec[col["datum"]] = v.Rost, v.Avser, datum
		rad, err := parseRad(rec, col, rm)
		if err != nil {
			return nil, fmt.Errorf("voteringlista: %w", err)
		}
		out = append(out, rad)
	}
	return out, nil
}

// ---- bulkfil med en rad per ledamot och votering ----

type rostRad struct {
	Bet, VotID, IID, Parti, Rost, Avser, Datum string
	Punkt                                      int
}

// Kolumnordning i filer utan rubrikrad (2002/03 och framåt).
var modernKolumner = []string{"rm", "beteckning", "votering_id", "punkt", "namn", "intressent_id",
	"parti", "valkrets", "rost", "avser", "banknummer", "kon", "fodd", "datum"}

const (
	maxCSVBytes = 256 << 20 // okomprimerad bulkfil
	maxRader    = 2_000_000
)

func parseBulkZip(zb []byte, rm Riksmote) ([]rostRad, error) {
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil {
		return nil, fmt.Errorf("bulkfil: %w", err)
	}
	var csvFiles []*zip.File
	for _, f := range zr.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			csvFiles = append(csvFiles, f)
		}
	}
	if len(csvFiles) != 1 {
		return nil, fmt.Errorf("bulkfil: väntade exakt en csv-fil, fick %d", len(csvFiles))
	}
	rc, err := csvFiles[0].Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxCSVBytes+1))
	if err != nil {
		return nil, fmt.Errorf("bulkfil: %w", err)
	}
	if len(data) > maxCSVBytes {
		return nil, fmt.Errorf("bulkfil: okomprimerad fil större än %d byte", maxCSVBytes)
	}
	return parseBulkCSV(data, rm)
}

func parseBulkCSV(data []byte, rm Riksmote) ([]rostRad, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = len(modernKolumner)
	cr.ReuseRecord = true

	col := map[string]int{}
	for i, n := range modernKolumner {
		col[n] = i
	}
	var out []rostRad
	for line := 1; ; line++ {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("bulkfil rad %d: %w", line, err)
		}
		if line == 1 && rec[0] == "rm" { // äldre filer har rubrikrad
			col = map[string]int{}
			for i, n := range rec {
				col[n] = i
			}
			for _, n := range modernKolumner {
				if _, ok := col[n]; !ok {
					return nil, fmt.Errorf("bulkfil: kolumnen %q saknas", n)
				}
			}
			continue
		}
		if len(out) >= maxRader {
			return nil, fmt.Errorf("bulkfil: fler än %d rader", maxRader)
		}
		r, err := parseRad(rec, col, rm)
		if err != nil {
			return nil, fmt.Errorf("bulkfil rad %d: %w", line, err)
		}
		out = append(out, r)
	}
	return out, nil
}

func parseRad(rec []string, col map[string]int, rm Riksmote) (rostRad, error) {
	get := func(n string) string { return rec[col[n]] }
	var r rostRad
	var err error
	if got, err := ParseRiksmote(get("rm")); err != nil || got != rm {
		return r, fieldErr{"rm", get("rm"), "hör inte till " + rm.String()}
	}
	if r.Bet, err = checkBet(get("beteckning")); err != nil {
		return r, err
	}
	if r.VotID, err = checkVoteringID(get("votering_id")); err != nil {
		return r, err
	}
	if r.Punkt, err = checkPunkt(get("punkt")); err != nil {
		return r, err
	}
	if iid := get("intressent_id"); iid != "?" && iid != "" { // saknas i data före 2002/03
		if r.IID, err = checkIID(iid); err != nil {
			return r, err
		}
	}
	if r.Parti, err = checkParti(get("parti")); err != nil {
		return r, err
	}
	if r.Rost, err = checkRost(get("rost")); err != nil {
		return r, err
	}
	if r.Avser, err = checkAvser(get("avser")); err != nil {
		return r, err
	}
	// Voteringar utan betänkande (t.ex. statsministeromröstning) saknar datum
	// i bulkfilen; det hämtas då från voteringen själv.
	if d := get("datum"); d != "" {
		if r.Datum, err = checkDatum(d); err != nil {
			return r, err
		}
	}
	return r, nil
}

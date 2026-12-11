package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Voteringsarkivet: granskningar och sakfrågor kan peka på voteringar från
// riksmöten som inte hämtas i sin helhet (t.ex. en omsvängning som sträcker
// sig över tio år). Bara de voteringarna sparas, i _data/voteringsarkiv.json,
// med utfall per parti och röst per ledamot.

type ArkivVotering struct {
	Votering
	RM     string            `json:"rm"`
	Roster map[string]string `json:"roster"` // intressent_id -> röst (saknas före 2002/03)
}

type ArkivFil struct {
	Voteringar []ArkivVotering `json:"voteringar"`
}

type voteringRef struct {
	ID string
	RM Riksmote // 0 = okänt, slås upp hos riksdagen
}

var (
	// Fungerar för både blockstil och flödesstil ({ typ: ledamot, id: "…" }).
	reRefVotering = regexp.MustCompile(`\bvotering_id:\s*["']?([^"'\s,}#]+)`)
	reRefLedamot  = regexp.MustCompile(`\bid:\s*["']?([0-9]{6,20})\b`)
)

// frontMatter returnerar front matter (mellan de två första ---).
func frontMatter(b []byte) []byte {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var out bytes.Buffer
	n := 0
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "---" {
			n++
			if n == 2 {
				return out.Bytes()
			}
			continue
		}
		if n == 1 {
			out.WriteString(sc.Text())
			out.WriteByte('\n')
		}
	}
	return nil
}

// referenser läser votering_id och ledamots-id ur front matter i
// _granskningar/ och _fragor/. Ett votering_id kan skrivas "1995/96:JuU01M5H"
// när riksmötet inte går att slå upp (voteringar före 2002/03).
func (f *Fetcher) referenser() ([]voteringRef, []string, error) {
	vset := map[string]voteringRef{}
	lset := map[string]bool{}
	for _, dir := range []string{"_granskningar", "_fragor"} {
		err := filepath.WalkDir(filepath.Join(f.root, dir), func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir
			}
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fm := frontMatter(b)
			for _, m := range reRefVotering.FindAllSubmatch(fm, -1) {
				ref, err := parseRef(string(m[1]))
				if err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
				if prev, ok := vset[ref.ID]; ok && prev.RM != 0 && ref.RM != 0 && prev.RM != ref.RM {
					return fmt.Errorf("%s: votering %s anges med två olika riksmöten", p, ref.ID)
				}
				if ref.RM == 0 {
					ref.RM = vset[ref.ID].RM
				}
				vset[ref.ID] = ref
			}
			for _, m := range reRefLedamot.FindAllSubmatch(fm, -1) {
				lset[string(m[1])] = true
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	refs := make([]voteringRef, 0, len(vset))
	for _, r := range vset {
		refs = append(refs, r)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	led := make([]string, 0, len(lset))
	for id := range lset {
		led = append(led, id)
	}
	sort.Strings(led)
	return refs, led, nil
}

func parseRef(s string) (voteringRef, error) {
	var r voteringRef
	id := s
	if i := strings.LastIndex(s, ":"); i > 0 {
		rm, err := ParseRiksmote(s[:i])
		if err != nil {
			return r, err
		}
		r.RM, id = rm, s[i+1:]
	}
	id, err := checkVoteringID(id)
	if err != nil {
		return r, err
	}
	r.ID = id
	return r, nil
}

// kandaVoteringar ger id:n för alla voteringar som redan finns i
// _data/voteringar/ (inklusive det som hämtats i den här körningen).
func (f *Fetcher) kandaVoteringar() (map[string]bool, error) {
	known := map[string]bool{}
	for p, b := range f.files {
		if filepath.Dir(p) == f.data("voteringar") {
			if err := addIDs(b, known); err != nil {
				return nil, err
			}
		}
	}
	entries, err := os.ReadDir(f.data("voteringar"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		p := filepath.Join(f.data("voteringar"), e.Name())
		if _, planned := f.files[p]; planned || !strings.HasSuffix(p, ".json") {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if err := addIDs(b, known); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	return known, nil
}

var reVotID = regexp.MustCompile(`"id":\s*"([^"]+)"`)

func addIDs(b []byte, known map[string]bool) error {
	for _, m := range reVotID.FindAllSubmatch(b, -1) {
		known[string(m[1])] = true
	}
	return nil
}

func (f *Fetcher) runArkiv(ctx context.Context, refs []voteringRef) error {
	known, err := f.kandaVoteringar()
	if err != nil {
		return err
	}
	var old ArkivFil
	if _, err := readJSON(f.data("voteringsarkiv.json"), &old); err != nil {
		return err
	}
	cache := map[string]ArkivVotering{}
	for _, v := range old.Voteringar {
		cache[v.ID] = v
	}

	var out []ArkivVotering
	perRM := map[Riksmote][]string{}
	for _, r := range refs {
		if known[r.ID] {
			continue // finns redan i ett hämtat riksmöte
		}
		if c, ok := cache[r.ID]; ok {
			out = append(out, c)
			continue
		}
		rm := r.RM
		if rm == 0 {
			b, err := f.c.Get(ctx, "/votering/"+r.ID+"/json", nil, maxVotering)
			if err != nil {
				return err
			}
			d, err := parseVoteringDok(b)
			if errors.Is(err, errTomVotering) {
				return fmt.Errorf("votering %s finns inte hos riksdagen; för voteringar före 2002/03, skriv votering_id: \"1995/96:%s\"", r.ID, r.ID)
			}
			if err != nil {
				return err
			}
			if rm, err = ParseRiksmote(d.RM); err != nil {
				return fmt.Errorf("votering %s: %w", r.ID, err)
			}
		}
		perRM[rm] = append(perRM[rm], r.ID)
	}

	rms := make([]Riksmote, 0, len(perRM))
	for rm := range perRM {
		rms = append(rms, rm)
	}
	sort.Slice(rms, func(i, j int) bool { return rms[i] < rms[j] })
	for _, rm := range rms {
		want := map[string]bool{}
		for _, id := range perRM[rm] {
			want[id] = true
		}
		f.log.Printf("arkiv %s: hämtar %d voteringar", rm, len(want))
		zb, err := f.c.Get(ctx, "/dataset/votering/votering-"+rm.Compact()+".csv.zip", nil, maxBulkZip)
		if err != nil {
			return fmt.Errorf("arkiv %s: %w", rm, err)
		}
		rader, err := parseBulkZip(zb, rm)
		if err != nil {
			return fmt.Errorf("arkiv %s: %w", rm, err)
		}
		var valda []rostRad
		finns := map[string]bool{}
		for _, r := range rader {
			if want[r.VotID] {
				valda = append(valda, r)
				finns[r.VotID] = true
			}
		}
		// Enstaka voteringar (t.ex. "Fråga om hänvisning") saknas i bulkfilen.
		// De hämtas då via voteringlista för sin beteckning.
		for _, id := range perRM[rm] {
			if finns[id] {
				continue
			}
			extra, err := f.franVoteringlista(ctx, rm, id)
			if err != nil {
				return fmt.Errorf("arkiv %s: %w", rm, err)
			}
			valda = append(valda, extra...)
		}
		vots, roster, err := aggregate(valda)
		if err != nil {
			return err
		}
		for id := range want {
			if vots[id] == nil {
				return fmt.Errorf("arkiv %s: votering %s finns inte i riksmötets bulkfil", rm, id)
			}
		}
		if err := f.addMetadata(ctx, rm, vots, nil, true); err != nil {
			return fmt.Errorf("arkiv %s: %w", rm, err)
		}
		for id, v := range vots {
			if v.Datum == "" {
				return fmt.Errorf("arkiv: votering %s saknar datum", id)
			}
			av := ArkivVotering{Votering: *v, RM: rm.String(), Roster: map[string]string{}}
			for iid, m := range roster {
				if r, ok := m[id]; ok {
					av.Roster[iid] = r
				}
			}
			out = append(out, av)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Datum != out[j].Datum {
			return out[i].Datum < out[j].Datum
		}
		return out[i].ID < out[j].ID
	})
	if out == nil {
		out = []ArkivVotering{}
	}
	return f.put(f.data("voteringsarkiv.json"), ArkivFil{Voteringar: out})
}

func (f *Fetcher) franVoteringlista(ctx context.Context, rm Riksmote, id string) ([]rostRad, error) {
	b, err := f.c.Get(ctx, "/votering/"+id+"/json", nil, maxVotering)
	if err != nil {
		return nil, err
	}
	d, err := parseVoteringDok(b)
	if err != nil {
		return nil, fmt.Errorf("votering %s: %w", id, err)
	}
	bet, err := checkBet(d.Beteckning)
	if err != nil {
		return nil, fmt.Errorf("votering %s: %w", id, err)
	}
	datum, err := checkDatum(d.Datum)
	if err != nil {
		return nil, fmt.Errorf("votering %s: %w", id, err)
	}
	q := url.Values{"rm": {rm.String()}, "bet": {bet}, "utformat": {"json"}, "sz": {"10000"}}
	lb, err := f.c.Get(ctx, "/voteringlista/", q, maxDoklista)
	if err != nil {
		return nil, err
	}
	rader, err := parseVoteringlista(lb, rm, datum)
	if err != nil {
		return nil, err
	}
	var out []rostRad
	for _, r := range rader {
		if r.VotID == id {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("votering %s finns varken i bulkfilen eller i voteringlista", id)
	}
	return out, nil
}

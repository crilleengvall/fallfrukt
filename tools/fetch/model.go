package main

// Utdata till _data/. Fältnamnen är en del av mallarnas kontrakt.
// _data/ publiceras inte av Jekyll, så riksdagens id:n får finnas här.

type Ledamot struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Namn      string `json:"namn"`
	Fornamn   string `json:"fornamn"`
	Efternamn string `json:"efternamn"`
	Parti     string `json:"parti"`
	Valkrets  string `json:"valkrets"`
	Status    string `json:"status"`
	Tjanstgor bool   `json:"tjanstgor"` // status innehåller "tjänstgörande"
}

type Parti struct {
	Kod  string `json:"kod"`
	Namn string `json:"namn"`
	Slug string `json:"slug"`
}

type Utfall struct {
	Ja          int `json:"ja"`
	Nej         int `json:"nej"`
	Avstar      int `json:"avstar"`
	Franvarande int `json:"franvarande"`
}

func (u *Utfall) add(rost string) {
	switch rost {
	case "Ja":
		u.Ja++
	case "Nej":
		u.Nej++
	case "Avstår":
		u.Avstar++
	case "Frånvarande":
		u.Franvarande++
	}
}

type Votering struct {
	ID         string            `json:"id"`
	Datum      string            `json:"datum"`
	Beteckning string            `json:"beteckning"`
	Punkt      int               `json:"punkt"`
	Avser      string            `json:"avser"`
	Rubrik     string            `json:"rubrik"`  // punktens rubrik
	Titel      string            `json:"titel"`   // betänkandets titel
	Forslag    string            `json:"forslag"` // utskottets förslag i sak: vad ett ja betydde
	DokID      string            `json:"dok_id"`  // för källänk till riksdagen.se
	Utfall     map[string]Utfall `json:"utfall"`  // per partikod
	Totalt     Utfall            `json:"totalt"`
}

type VoteringFil struct {
	RM         string     `json:"rm"`
	Voteringar []Votering `json:"voteringar"`
}

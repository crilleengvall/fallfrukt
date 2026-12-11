// Command fetch hämtar ledamöter och voteringar från riksdagens öppna data
// och skriver stabil, sorterad JSON till _data/ samt stubbar till
// _ledamoter/ och _partier/.
//
//	go -C tools/fetch run . -root ../..               # innevarande riksmöte
//	go -C tools/fetch run . -root ../.. -rm 2025/26,2026/27
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

func main() {
	root := flag.String("root", ".", "sajtens rotkatalog (där _data/ ligger)")
	rmFlag := flag.String("rm", "", "riksmöte, kommaseparerade, t.ex. 2025/26 (standard: innevarande)")
	base := flag.String("base", "https://data.riksdagen.se", "bas-URL för riksdagens öppna data")
	interval := flag.Duration("interval", time.Second, "minsta tid mellan anrop")
	timeout := flag.Duration("timeout", 2*time.Minute, "timeout per anrop")
	total := flag.Duration("total", 45*time.Minute, "maximal total körtid")
	flag.Parse()

	logger := log.New(os.Stderr, "fetch: ", 0)

	rms := []Riksmote{CurrentRiksmote(time.Now())}
	if *rmFlag != "" {
		rms = nil
		for _, s := range strings.Split(*rmFlag, ",") {
			rm, err := ParseRiksmote(strings.TrimSpace(s))
			if err != nil {
				logger.Fatal(err)
			}
			rms = append(rms, rm)
		}
	}
	if _, err := os.Stat(*root); err != nil {
		logger.Fatalf("-root: %v", err)
	}

	c, err := NewClient(*base, *interval, *timeout)
	if err != nil {
		logger.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *total)
	defer cancel()

	f := &Fetcher{c: c, root: *root, log: logger, minPersoner: 300, maxPersoner: 450}
	if err := f.Run(ctx, rms); err != nil {
		fmt.Fprintln(os.Stderr, "fetch: AVBRUTET, inga filer skrevs:", err)
		os.Exit(1)
	}
}

# Fallfrukt

Statisk sajt (fallfrukt.com) som ställer vad svenska politiker sagt mot hur de
röstat. Specifikationen finns i `BRIEF.md`.

## Hämta data från riksdagen

Hämtskriptet ligger i `tools/fetch/` (Go, bara standardbiblioteket). Det läser
riksdagens öppna data och skriver sorterad JSON till `_data/` samt stubbar
(bara front matter) till `_ledamoter/` och `_partier/`.

```sh
go -C tools/fetch run . -root ../..                    # innevarande riksmöte
go -C tools/fetch run . -root ../.. -rm 2025/26,2026/27
go -C tools/fetch test ./...                           # tester mot sparade svar
```

Så fungerar det:

- **Voteringar** hämtas som en bulkfil per riksmöte
  (`/dataset/votering/votering-202526.csv.zip`). Rubrik och utskottets
  förslag per punkt hämtas från `dokumentstatus` för varje betänkande.
  Metadata som redan finns i `_data/voteringar/<rm>.json` återanvänds, så en
  nattlig körning gör bara några få anrop.
- **Ledamöter** kommer från personlistan. Ledamöter som har röstat men inte
  längre tjänstgör slås upp en och en. Ingen ledamot tas någonsin bort, och
  en tilldelad slug ändras aldrig, eftersom publicerade URL:er ska vara
  stabila.
- **Allt eller inget.** All data valideras (typer, format, längder,
  partikoder). Vid oväntat format avbryts körningen innan någon fil skrivs.
  En okänd partikod läggs till för hand i `tools/fetch/partier.go`.
- **Idempotent.** Filer skrivs bara om innehållet har ändrats. Två körningar
  i rad ger ingen diff.
- **Försiktig mot riksdagen.** Hämtskriptet gör högst ett anrop per sekund
  (`-interval`), har timeout per anrop och en total tidsgräns, begränsar
  svarsstorleken och skickar en User-Agent med kontaktväg. Det följer aldrig
  URL:er som står i svaren.

Första körningen för ett helt riksmöte tar ungefär 10 minuter. Därefter tar
den under en minut.

### Datafiler

| Fil | Innehåll |
|---|---|
| `_data/ledamoter.json` | id, slug, namn, parti, valkrets, status |
| `_data/partier.json` | kod, namn, slug |
| `_data/voteringar/<rm>.json` | per votering: id, datum, beteckning, punkt, avser, rubrik, titel, förslag, dok_id, utfall per parti, totalt |
| `_data/roster/<rm>/<ledamot-id>.json` | votering_id → Ja / Nej / Avstår / Frånvarande |
| `_data/statistik/<rm>.json` | färdigräknad röstfördelning och partilinje per ledamot och parti |
| `_data/riksmoten.json` | riksmöten med data, nyast först |

`<rm>` skrivs i kompakt form, till exempel `202526`. `_data/` publiceras inte.

Statistiken räknas i Go i stället för i Liquid, så att byggtiden inte växer
med antal ledamöter gånger antal voteringar. Partilinjen definieras på
sidan `/om/`.

## Bygga och se sajten lokalt

Kräver Ruby 3.2 eller senare och Bundler.

```sh
bundle config set --local path vendor/bundle
bundle install
bundle exec jekyll serve --port 4010   # http://127.0.0.1:4010/
bundle exec jekyll build               # till _site/, ska gå utan varningar
```

Källa: Sveriges riksdag.

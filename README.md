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

| `_data/voteringsarkiv.json` | voteringar som granskningar/sakfrågor pekar på men som ligger i riksmöten som inte hämtas i sin helhet |

Statistiken räknas i Go i stället för i Liquid, så att byggtiden inte växer
med antal ledamöter gånger antal voteringar. Partilinjen definieras på
sidan `/om/`.

## Skriva granskningar och sakfrågor

Granskningar ligger i `_granskningar/`, sakfrågor i `_fragor/`. De skrivs för
hand. Bygget **avbryts** med ett tydligt felmeddelande om något fattas eller inte
stämmer (`_plugins/fallfrukt.rb`):

- `forklaring` krävs för varje votering: vad ett ja eller nej innebar i sak.
  Ett ja betyder ofta "avslå motionen".
- Rösten (`rost`) kontrolleras mot riksdagens data. För en ledamot ska den
  vara ledamotens röst, för ett parti partiets linje. Utelämnas den hämtas den
  ur datan.
- Källänkar måste vara `https://`.
- `bedomning` för `typ: lofte`: `hallet`, `delvis`, `brutet`, `oklart`.
  För `typ: omsvangning`: `bytt_hallning`, `forneker`, `oklart`.

```yaml
---
title: Lovade X, röstade nej
date: 2026-12-11
typ: lofte                      # eller omsvangning
subjekt: { typ: ledamot, id: "0229760896014" }   # ledamot | parti (id = partikod) | minister
fraga: karnkraft                # valfri, slug i _fragor/
uttalande:                      # eller uttalanden: [ … ] (flera, för omsvängning)
  citat: …
  kalla_url: https://…
  kalla_namn: Dagens Nyheter    # valfri
  datum: 2025-09-15
  sammanhang: Partiledardebatt  # valfri
handling:                       # eller handlingar: [ … ]
  typ: votering
  votering_id: 00178723-112D-4742-8BE9-B606161A44DF
  rost: Nej                     # valfri, kontrolleras mot datan
  forklaring: Ja innebar att …
bedomning: brutet
motivering: …
---
```

En votering som inte finns i de hämtade riksmötena hämtas till arkivet nästa
gång hämtskriptet körs. För voteringar före 2002/03 måste riksmötet anges:
`votering_id: "1995/96:JuU01M5H"`. Varje votering som någon granskning eller
sakfråga pekar på får en egen sida under `/votering/<id>/`. Andra voteringar
får ingen.

Publicera bara granskningar och sakfrågor vars text är kontrollerad: allt
som ligger i `_granskningar/` och `_fragor/` indexeras. Fältet `exempel: true`
finns kvar för ren testning lokalt och visar en tydlig skylt, men ska inte
användas i det som pushas.

## Bygga och se sajten lokalt

Kräver Ruby 3.2 eller senare och Bundler.

```sh
bundle config set --local path vendor/bundle
bundle install
bundle exec jekyll serve --port 4010   # http://127.0.0.1:4010/
bundle exec jekyll build               # till _site/, ska gå utan varningar
```

Bygget kontrollerar att varje sida finns i `sitemap.xml` och att varje bild
finns i `sitemap-bilder.xml` (under sidan där den visas). Saknas något, eller
har en sida `sitemap: false`, avbryts bygget. Undantag är bara 404-sidan och
favicon (`_plugins/sitemap.rb`). Ingen sida får `noindex`.

## Lighthouse lokalt

Kräver Node 20 eller senare. Bygg först, sedan:

```sh
JEKYLL_ENV=production bundle exec jekyll build
npx @lhci/cli@0.17.0 autorun
```

`lighthouserc.json` mäter startsidan, en ledamot, ett parti och granskningslistan
i mobilläge (byt listan mot den första riktiga granskningen när den finns), tre körningar var. Allt under 95 i någon av de fyra kategorierna
fäller körningen. Rapporterna hamnar i `.lighthouseci/` och laddas inte upp
någonstans.

## GitHub Actions

- `kontroll.yml` körs vid varje push och pull request: `go vet` och `go test`
  för hämtskriptet, Jekyll-bygget (varningar fäller det) och Lighthouse CI.
- `hamta.yml` körs varje natt kl. 03.17 UTC och kan startas för hand under
  Actions. Den hämtar innevarande riksmöte, bygger sajten för att se att
  datan fungerar och committar bara om något har ändrats. Pushen gör att
  Cloudflare Pages bygger om.
- Alla actions är låsta till en commit-SHA. Grundbehörigheten är ingen alls;
  bara hämtjobbet får skriva till repot. Inga hemligheter behövs.
- Dependabot (`.github/dependabot.yml`) föreslår uppdateringar av gems,
  Go-moduler och actions varje vecka.

## Cloudflare Pages

Sajten byggs av Cloudflare Pages från `main`. Inställningar:

| Inställning | Värde |
|---|---|
| Byggkommando | `bundle exec jekyll build` |
| Utdatakatalog | `_site` |
| Produktionsgren | `main` |
| Miljövariabler | `JEKYLL_ENV=production` (Ruby-versionen läses från `.ruby-version`) |

1. Installera Cloudflares GitHub-app för repot en gång, i Cloudflares
   panel under Workers & Pages → Create → Pages → Connect to Git. Det är
   det enda steget som måste göras i webbläsaren, eftersom det är en
   GitHub-behörighet.
2. Skapa projektet med cf CLI (eller slutför guiden i panelen med värdena
   ovan):

   ```sh
   cf pages projects create --body '{
     "name": "fallfrukt",
     "production_branch": "main",
     "build_config": { "build_command": "bundle exec jekyll build", "destination_dir": "_site" },
     "source": { "type": "github", "config": {
       "owner": "crilleengvall", "repo_name": "fallfrukt", "production_branch": "main",
       "deployments_enabled": true, "production_deployments_enabled": true, "pr_comments_enabled": false } },
     "deployment_configs": {
       "production": { "env_vars": { "JEKYLL_ENV": { "type": "plain_text", "value": "production" } } },
       "preview":    { "env_vars": { "JEKYLL_ENV": { "type": "plain_text", "value": "production" } } } }
   }'
   ```

3. Koppla domänerna. Huvudadressen är **www.fallfrukt.com** (`url` i
   `_config.yml`). Båda namnen kopplas till projektet och får en proxad
   CNAME till `fallfrukt.pages.dev`; en Redirect Rule i zonen skickar sedan
   `fallfrukt.com/*` vidare till `https://www.fallfrukt.com/*` med 301.

   ```sh
   cf pages projects domains create fallfrukt --name www.fallfrukt.com
   cf pages projects domains create fallfrukt --name fallfrukt.com
   cf dns records create -z fallfrukt.com --type CNAME --name www --content fallfrukt.pages.dev --proxied
   cf dns records create -z fallfrukt.com --type CNAME --name fallfrukt.com --content fallfrukt.pages.dev --proxied
   ```

   Omdirigeringen (Rules → Redirect Rules i panelen, eller fasen
   `http_request_dynamic_redirect` via API:t): uttryck
   `(http.host eq "fallfrukt.com")`, mål
   `concat("https://www.fallfrukt.com", http.request.uri.path)`, statuskod 301,
   behåll query string.

4. När första bygget är klart, kontrollera headrarna mot den driftsatta
   sajten och öppna några sidor med webbläsarens konsol öppen. CSP ska inte
   ge några fel.

   ```sh
   tools/kontrollera-headrar.sh https://www.fallfrukt.com
   ```

`_headers` sätter CSP, HSTS och övriga säkerhetsheadrar, och `_redirects`
tar hand om omdirigeringar när en publicerad URL ändras.

Källa: Sveriges riksdag.

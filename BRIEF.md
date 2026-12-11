# Fallfrukt – byggbrief

## Vad vi bygger
En statisk Jekyll-sajt på svenska, fallfrukt.com, som granskar svenska
politiker genom att ställa vad de sagt mot vad de gjort. Idén: ord är lätta
att slipa, handlingar är svåra att fejka. Täcker riksdagen och regeringen.

## Ton och tema
- Saklig med lätt vass kant. Namnet syftar på frukt som fallit: löften som
  inte höll.
- Träd och frukt som diskret bildspråk (uttalande = "löv", handling =
  "frukt"). Inga bibelcitat eller religiösa referenser.
- Samma metod och samma mallar för alla partier. Ingen partifärgad retorik.
- Håll alltid isär fakta (röstade nej) och omdöme (bröt löftet). Omdömet
  ska vara visuellt skilt från rådatan och ha en länk till källan.

## Arkitektur
- Jekyll, inga plugins som kräver specialbygge utöver det som går att köra
  med vanligt `bundle exec jekyll build`.
- Ett hämtskript i Go under `tools/fetch/` som läser öppna data och skriver
  JSON till `_data/` samt stubbfiler (bara front matter) till collections.
  Skriptet ska vara idempotent och ge stabil, sorterad utdata så att
  git-diffar blir små.
- GitHub Actions kör skriptet nattligt och committar ändringar. Push
  triggar bygge på Cloudflare Pages. Domän: fallfrukt.com.

## Datakällor
- Riksdagens öppna data (data.riksdagen.se): ledamöter, voteringar,
  anföranden (innehåller även ministrar), dokument/propositioner.
  Dokumentation: https://www.riksdagen.se/sv/dokument-och-lagar/riksdagens-oppna-data/
  LÄS DOKUMENTATIONEN och testa anropen innan du skriver kod. Anta inga
  endpoints eller fältnamn ur minnet.
- Budgetutfall från ESV kommer i ett senare steg. Bygg inget för det nu.
- Riksmöte ska vara en parameter, default innevarande.

## Struktur
```
_data/
  ledamoter.json        # id, namn, parti, valkrets, status
  partier.json
  voteringar/<rm>.json  # per votering: id, datum, beteckning, punkt,
                        # rubrik, utfall per parti
  roster/<rm>/<ledamot-id>.json
_ledamoter/   # stubbar, en per ledamot (genereras)
_partier/     # stubbar, en per parti (genereras)
_fragor/      # sakfrågor, skrivs för hand
_granskningar/# kärnan, skrivs för hand
_layouts/ _includes/ assets/
tools/fetch/
```

## Datamodell för en granskning (front matter)
```yaml
title:
subjekt: { typ: ledamot|parti|minister, id: }
fraga: <slug i _fragor>
uttalande:
  citat:
  kalla_url:
  datum:
  sammanhang:
handling:
  typ: votering|proposition|budget
  votering_id:
  rost: Ja|Nej|Avstår|Frånvarande
  forklaring:   # vad ett ja/nej faktiskt innebar i sak
bedomning: hallet|delvis|brutet|oklart
motivering:
```

## Viktiga fallgropar
- Riksdagen röstar om utskottets förslag. Ett "ja" betyder ofta "avslå
  motionen". Fältet `forklaring` är därför obligatoriskt och en granskning
  får aldrig härledas automatiskt ur röstdata.
- Frånvaro beror ofta på kvittning. Visa frånvaro neutralt, aldrig som
  ointresse.
- Generera inte en sida per votering. Bara voteringar som en granskning
  eller sakfråga pekar på får egen vy.
- Håll koll på byggtiden när datamängden växer.

## Juridik
- Varje sida med riksdagsdata ska ha "Källa: Sveriges riksdag".
- Datan innehåller personuppgifter. Publicera bara uppgifter om
  förtroendeuppdraget, inga privata uppgifter. Lägg en "Om sajten"-sida
  med metod, källor och kontaktväg för rättelser.

## Kvalitetskrav – gäller varje sida och varje publicerad JSON-fil
Sajten är statisk, så "API" betyder här de JSON-filer som publiceras
publikt samt hämtskriptet. Kraven gäller från milstolpe 1, inte som
efterarbete.

### SEO
- Unik `<title>` och meta description per sida, genererade ur datan
  (t.ex. "Anna Andersson (S) – röster och granskningar | Fallfrukt").
- Canonical-länk, `lang="sv"`, en enda `<h1>`, semantisk HTML.
- `sitemap.xml`, `robots.txt`, Open Graph- och Twitter-taggar.
- Hela sajten ska gå att indexera: ingen `noindex`, inga spärrar i
  `robots.txt`.
- Varje sida och varje bild (och andra publicerade filer som PDF:er) ska
  finnas i en sitemap. Sidor i `sitemap.xml`, bilder i en bildsitemap
  (`<image:image>` under sidan där bilden visas). Bygget ska fallera om
  något saknas.
- JSON-LD: `Person` på ledamotssidor, `Organization` på partisidor,
  `Article` på granskningar.
- Rena, stabila URL:er (`/ledamot/<slug>/`). En URL som publicerats får
  inte ändras utan redirect i `_redirects`.
- Använd jekyll-seo-tag och jekyll-sitemap i stället för egen kod.

### Lighthouse
- Mål: minst 95 i Performance, Accessibility, Best Practices och SEO,
  mätt på mobil.
- Lighthouse CI körs i GitHub Actions mot startsidan, en ledamotssida,
  en partisida och en granskning. Bygget ska fallera under tröskeln.
- Inga webbfonter från tredje part, inga ramverk, ingen JavaScript som
  krävs för innehållet. Bilder i moderna format med width/height satta.
- WCAG 2.1 AA: kontrast, tangentbordsnavigering, alt-texter, och
  röstutfall får aldrig förmedlas enbart med färg.

### Säkerhet
- All data utifrån är opålitlig indata. Allt från riksdagens API ska
  escapas i mallarna (`| escape`), aldrig skrivas ut rått. Hämtskriptet
  validerar typer och längder och avbryter vid oväntat format i stället
  för att skriva trasig data.
- `_headers` för Cloudflare Pages med strikt Content-Security-Policy
  (ingen `unsafe-inline`), HSTS, `X-Content-Type-Options: nosniff`,
  `Referrer-Policy`, `Permissions-Policy` och `frame-ancestors 'none'`.
- Inga tredjepartsskript, ingen spårning, inga cookies.
- Publicerade JSON-filer: rätt Content-Type, inga fält utöver de som
  visas på sajten, inga interna id:n eller felsökningsdata.
- GitHub Actions: minsta möjliga `permissions`, actions pinnade till
  commit-SHA, inga hemligheter i repot, Dependabot påslaget för gems,
  Go-moduler och actions.
- Hämtskriptet: timeout, begränsad svarsstorlek, rimlig anropstakt mot
  riksdagens API och en tydlig User-Agent med kontaktadress.

## Milstolpar – stanna och visa mig efter varje
1. Hämtskript för ledamöter och voteringar för ett riksmöte, med tester
   mot sparade exempelsvar.
2. Ledamots- och partisidor med rå röststatistik (antal ja/nej/avstår/
   frånvarande, andel röster i linje med partiet).
3. Layout och startsida. Collections för sakfrågor och granskningar, plus
   tre exempelgranskningar som tydligt märks som exempel med påhittat
   innehåll. Jag skriver de riktiga själv.
4. GitHub Actions för nattlig hämtning och anvisningar för Cloudflare
   Pages-kopplingen.

## Klart när
- `bundle exec jekyll build` går igenom utan varningar.
- Hämtskriptet kan köras två gånger i rad utan diff.
- Lighthouse CI är grönt (minst 95 i alla fyra kategorier) på de fyra
  sidtyperna.
- Säkerhetsheadrarna är verifierade mot den driftsatta sajten, och CSP
  ger inga fel i konsolen.
- Sajten fungerar utan JavaScript och är läsbar på mobil.
- README beskriver hur man kör hämtning, bygge och Lighthouse lokalt.

#!/bin/sh
# Kontrollerar säkerhetsheadrar och Content-Type mot en driftsatt sajt.
# Användning: tools/kontrollera-headrar.sh [https://www.fallfrukt.com]
set -eu
BAS="${1:-https://www.fallfrukt.com}"
fel=0

krav() { # url header mönster
  rad=$(curl -sSI --max-time 20 "$1" | tr -d '\r' | grep -i "^$2:" || true)
  if printf '%s' "$rad" | grep -Eqi "$3"; then
    printf 'OK    %s  %s\n' "$2" "$1"
  else
    printf 'FEL   %s  %s  (fick: %s)\n' "$2" "$1" "${rad:-saknas}"
    fel=1
  fi
}

for sida in / /om/ /sitemap.xml; do
  u="$BAS$sida"
  krav "$u" content-security-policy "default-src 'none'"
  krav "$u" content-security-policy "frame-ancestors 'none'"
  krav "$u" strict-transport-security "max-age=[0-9]{8}"
  krav "$u" x-content-type-options "nosniff"
  krav "$u" referrer-policy "strict-origin-when-cross-origin"
  krav "$u" permissions-policy "."
done
if curl -sSI --max-time 20 "$BAS/" | tr -d '\r' | grep -qi "content-security-policy:.*unsafe-inline"; then
  echo "FEL   CSP innehåller unsafe-inline"; fel=1
fi
krav "$BAS/sitemap.xml" content-type "xml"
krav "$BAS/sitemap-bilder.xml" content-type "xml"
krav "$BAS/assets/img/valv.svg" content-type "image/svg\+xml"
krav "$BAS/robots.txt" content-type "text/plain"
krav "http://${BAS#https://}/" location "^location: https://"
# Utan www ska gå till www, med sökvägen kvar.
krav "https://fallfrukt.com/om/" location "^location: https://www\.fallfrukt\.com/om/"

exit $fel

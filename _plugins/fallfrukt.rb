# frozen_string_literal: true

# Fallfrukt: validerar granskningar och sakfrågor, kopplar dem till
# röstdatan och skapar en vy per votering som någon av dem pekar på.
#
# Bygget avbryts (FatalException) om en granskning är ofullständig eller om
# en angiven röst inte stämmer med riksdagens data. En granskning får aldrig
# härledas ur röstdata: forklaring och motivering skrivs för hand.

require "date"

module Fallfrukt
  ROSTER = %w[Ja Nej Avstår Frånvarande].freeze
  HANDLINGSTYPER = %w[votering proposition budget].freeze
  SUBJEKTTYPER = %w[ledamot parti minister exempel].freeze
  BEDOMNINGAR = {
    "lofte" => %w[hallet delvis brutet oklart],
    "omsvangning" => %w[bytt_hallning forneker oklart],
  }.freeze

  class Fel < Jekyll::Errors::FatalException; end

  module_function

  def fel!(doc, msg)
    raise Fel, "#{doc.relative_path}: #{msg}"
  end

  def text?(v)
    v.is_a?(String) && !v.strip.empty?
  end

  def datum(doc, v, falt)
    s = v.is_a?(Date) || v.is_a?(Time) ? v.strftime("%Y-%m-%d") : v.to_s
    fel!(doc, "#{falt} ska vara ett datum ÅÅÅÅ-MM-DD, fick #{v.inspect}") unless s.match?(/\A\d{4}-\d{2}-\d{2}\z/)
    Date.iso8601(s)
    s
  rescue Date::Error
    fel!(doc, "#{falt}: ogiltigt datum #{v.inspect}")
  end

  def https_url(doc, v, falt)
    fel!(doc, "#{falt} ska vara en https-länk, fick #{v.inspect}") unless v.is_a?(String) && v.match?(%r{\Ahttps://[^\s<>"]+\z})
    v
  end

  # Partiets linje: det alternativ flest närvarande valde; nil vid lika.
  def partilinje(u)
    return nil unless u
    alt = [["Ja", u["ja"]], ["Nej", u["nej"]], ["Avstår", u["avstar"]]]
    max = alt.map(&:last).max
    return nil if max.nil? || max <= 0
    vinnare = alt.select { |_, n| n == max }
    vinnare.size == 1 ? vinnare[0][0] : nil
  end

  # id -> votering-hash (med "rm" och "rm_kod"), från hämtade riksmöten och arkivet.
  def voteringsindex(site)
    idx = {}
    (site.data["voteringar"] || {}).each do |kod, fil|
      (fil["voteringar"] || []).each do |v|
        idx[v["id"]] = v.merge("rm" => fil["rm"], "rm_kod" => kod)
      end
    end
    ((site.data["voteringsarkiv"] || {})["voteringar"] || []).each do |v|
      idx[v["id"]] ||= v.merge("rm_kod" => nil)
    end
    idx
  end

  def rost_for(site, vot, iid)
    if vot["rm_kod"]
      ((site.data["roster"] || {})[vot["rm_kod"]] || {}).dig(iid, vot["id"])
    else
      (vot["roster"] || {})[iid]
    end
  end

  def normalisera_id(id)
    s = id.to_s.strip
    s = s.split(":", 2).last if s.match?(%r{\A\d{4}/\d{2,4}:})
    s.match?(/\A\h{8}-\h{4}-\h{4}-\h{4}-\h{12}\z/) ? s.upcase : s
  end

  def votering_url(vot)
    "/votering/#{vot['id'].downcase}/"
  end

  class Generator < Jekyll::Generator
    safe true
    priority :high

    def generate(site)
      @site = site
      @idx = Fallfrukt.voteringsindex(site)
      @led = (site.data["ledamoter"] || []).to_h { |l| [l["id"], l] }
      @partier = (site.data["partier"] || []).to_h { |p| [p["kod"], p] }
      @refererad = Hash.new { |h, k| h[k] = [] }

      fragor = site.collections["fragor"]&.docs || []
      @fraga_slugs = fragor.map { |d| d.basename_without_ext }
      fragor.each { |d| fraga(d) }
      (site.collections["granskningar"]&.docs || []).each { |d| granskning(d) }
      voteringsvyer
    end

    private

    def hitta_votering(doc, id, falt)
      vid = Fallfrukt.normalisera_id(id)
      vot = @idx[vid]
      Fallfrukt.fel!(doc, "#{falt}: votering #{id} finns inte i datan. Kör hämtskriptet (tools/fetch) så hämtas den till arkivet.") unless vot
      @refererad[vid] << doc unless @refererad[vid].include?(doc)
      vot
    end

    def subjekt(doc, s)
      Fallfrukt.fel!(doc, "subjekt saknas") unless s.is_a?(Hash)
      typ = s["typ"].to_s
      Fallfrukt.fel!(doc, "subjekt.typ ska vara en av #{SUBJEKTTYPER.join(', ')}") unless SUBJEKTTYPER.include?(typ)
      case typ
      when "ledamot"
        l = @led[s["id"].to_s]
        Fallfrukt.fel!(doc, "subjekt.id #{s['id'].inspect} finns inte i ledamoter.json. Kör hämtskriptet.") unless l
        p = @partier[l["parti"]]
        { "typ" => typ, "id" => l["id"], "namn" => l["namn"], "parti" => l["parti"], "parti_namn" => p && p["namn"], "url" => "/ledamot/#{l['slug']}/" }
      when "parti"
        p = @partier[s["id"].to_s]
        Fallfrukt.fel!(doc, "subjekt.id ska vara en partikod i partier.json, fick #{s['id'].inspect}") unless p
        { "typ" => typ, "id" => p["kod"], "namn" => p["namn"], "parti" => p["kod"], "parti_namn" => p["namn"], "url" => "/parti/#{p['slug']}/" }
      when "minister"
        Fallfrukt.fel!(doc, "subjekt.namn krävs för minister") unless Fallfrukt.text?(s["namn"])
        { "typ" => typ, "id" => s["id"].to_s, "namn" => s["namn"], "parti" => s["parti"], "roll" => s["roll"] }
      when "exempel"
        Fallfrukt.fel!(doc, "subjekt.typ exempel kräver exempel: true") unless doc.data["exempel"] == true
        Fallfrukt.fel!(doc, "subjekt.namn krävs") unless Fallfrukt.text?(s["namn"])
        { "typ" => typ, "id" => "", "namn" => s["namn"], "parti" => s["parti"], "parti_namn" => s["parti_namn"] }
      end
    end

    def uttalanden(doc)
      lista = doc.data["uttalanden"] || (doc.data["uttalande"] && [doc.data["uttalande"]])
      Fallfrukt.fel!(doc, "minst ett uttalande krävs (uttalande eller uttalanden)") unless lista.is_a?(Array) && !lista.empty?
      lista.each_with_index.map do |u, i|
        f = "uttalanden[#{i}]"
        Fallfrukt.fel!(doc, "#{f} ska vara en mappning") unless u.is_a?(Hash)
        Fallfrukt.fel!(doc, "#{f}.citat saknas") unless Fallfrukt.text?(u["citat"])
        {
          "slag" => "uttalande",
          "citat" => u["citat"].strip,
          "kalla_url" => Fallfrukt.https_url(doc, u["kalla_url"], "#{f}.kalla_url"),
          "kalla_namn" => u["kalla_namn"],
          "datum" => Fallfrukt.datum(doc, u["datum"], "#{f}.datum"),
          "sammanhang" => u["sammanhang"],
        }
      end
    end

    def handlingar(doc, subj)
      lista = doc.data["handlingar"] || (doc.data["handling"] && [doc.data["handling"]])
      Fallfrukt.fel!(doc, "minst en handling krävs (handling eller handlingar)") unless lista.is_a?(Array) && !lista.empty?
      lista.each_with_index.map do |h, i|
        f = "handlingar[#{i}]"
        Fallfrukt.fel!(doc, "#{f} ska vara en mappning") unless h.is_a?(Hash)
        typ = h["typ"].to_s
        Fallfrukt.fel!(doc, "#{f}.typ ska vara en av #{HANDLINGSTYPER.join(', ')}") unless HANDLINGSTYPER.include?(typ)
        # Ett ja betyder ofta "avslå motionen": förklaringen är obligatorisk.
        Fallfrukt.fel!(doc, "#{f}.forklaring saknas: förklara vad rösten innebar i sak") unless Fallfrukt.text?(h["forklaring"])
        rost = h["rost"]
        Fallfrukt.fel!(doc, "#{f}.rost ska vara en av #{ROSTER.join(', ')}") if rost && !ROSTER.include?(rost)
        e = { "slag" => "handling", "typ" => typ, "forklaring" => h["forklaring"].strip, "rost" => rost }
        if typ == "votering"
          Fallfrukt.fel!(doc, "#{f}.votering_id saknas") unless h["votering_id"]
          vot = hitta_votering(doc, h["votering_id"], f)
          e["votering"] = vot
          e["datum"] = vot["datum"]
          e["url"] = Fallfrukt.votering_url(vot)
          kontrollera_rost(doc, f, subj, vot, e)
        else
          e["datum"] = Fallfrukt.datum(doc, h["datum"], "#{f}.datum")
          e["kalla_url"] = Fallfrukt.https_url(doc, h["kalla_url"], "#{f}.kalla_url")
          e["rubrik"] = h["rubrik"]
          Fallfrukt.fel!(doc, "#{f}.rubrik saknas") unless Fallfrukt.text?(h["rubrik"])
        end
        e
      end
    end

    # Den handskrivna rösten måste stämma med riksdagens data.
    def kontrollera_rost(doc, f, subj, vot, e)
      case subj["typ"]
      when "ledamot"
        data = Fallfrukt.rost_for(@site, vot, subj["id"])
        Fallfrukt.fel!(doc, "#{f}: #{subj['namn']} har ingen röst i votering #{vot['id']}") unless data
        Fallfrukt.fel!(doc, "#{f}.rost är #{e['rost']} men riksdagens data säger #{data}") if e["rost"] && e["rost"] != data
        e["rost"] = data
        e["parti_utfall"] = vot["utfall"][subj["parti"]]
      when "parti"
        u = vot["utfall"][subj["id"]]
        Fallfrukt.fel!(doc, "#{f}: partiet #{subj['id']} deltog inte i votering #{vot['id']}") unless u
        linje = Fallfrukt.partilinje(u)
        if e["rost"] && e["rost"] != linje
          Fallfrukt.fel!(doc, "#{f}.rost är #{e['rost']} men partiets linje enligt datan är #{linje || 'delad'}")
        end
        e["rost"] = linje
        e["parti_utfall"] = u
      when "exempel"
        Fallfrukt.fel!(doc, "#{f}.rost krävs för exempel") unless e["rost"]
      end
    end

    def granskning(doc)
      d = doc.data
      Fallfrukt.fel!(doc, "title saknas") unless Fallfrukt.text?(d["title"])
      Fallfrukt.fel!(doc, "date saknas") unless d["date"]
      typ = (d["typ"] || "lofte").to_s
      Fallfrukt.fel!(doc, "typ ska vara lofte eller omsvangning") unless BEDOMNINGAR.key?(typ)
      Fallfrukt.fel!(doc, "bedomning ska vara en av #{BEDOMNINGAR[typ].join(', ')} för typ #{typ}") unless BEDOMNINGAR[typ].include?(d["bedomning"])
      Fallfrukt.fel!(doc, "motivering saknas") unless Fallfrukt.text?(d["motivering"])
      if d["fraga"] && !@fraga_slugs.include?(d["fraga"])
        Fallfrukt.fel!(doc, "fraga #{d['fraga'].inspect} finns inte i _fragor/")
      end

      subj = subjekt(doc, d["subjekt"])
      utt = uttalanden(doc)
      han = handlingar(doc, subj)
      if typ == "omsvangning" && (han.size < 2 && utt.size < 2)
        Fallfrukt.fel!(doc, "en omsvängning behöver minst två handlingar eller två uttalanden över tid")
      end

      d["typ"] = typ
      d["subjekt_info"] = subj
      d["tidslinje"] = (utt + han).sort_by.with_index { |e, i| [e["datum"], e["slag"] == "uttalande" ? 0 : 1, i] }
      d["kallor"] = utt.map { |u| u["kalla_url"] } + han.map { |h| h["kalla_url"] || (h["votering"] && h["votering"]["dok_id"].to_s != "" ? "https://data.riksdagen.se/dokument/#{h['votering']['dok_id']}" : nil) }.compact
      d["description"] ||= "#{subj['namn']}: vad som sades och hur det röstades. Fakta med källor och Fallfrukts bedömning."
      exempel!(doc)
    end

    def fraga(doc)
      d = doc.data
      Fallfrukt.fel!(doc, "title saknas") unless Fallfrukt.text?(d["title"])
      Fallfrukt.fel!(doc, "beskrivning saknas") unless Fallfrukt.text?(d["beskrivning"])
      lista = d["voteringar"]
      Fallfrukt.fel!(doc, "voteringar ska vara en lista") unless lista.is_a?(Array) && !lista.empty?
      rader = lista.each_with_index.map do |r, i|
        f = "voteringar[#{i}]"
        Fallfrukt.fel!(doc, "#{f}.forklaring saknas: förklara vad ett ja innebar i sak") unless r.is_a?(Hash) && Fallfrukt.text?(r["forklaring"])
        vot = hitta_votering(doc, r["votering_id"], f)
        linjer = vot["utfall"].keys.reject { |k| k == "-" }.to_h { |k| [k, Fallfrukt.partilinje(vot["utfall"][k])] }
        { "votering" => vot, "url" => Fallfrukt.votering_url(vot), "forklaring" => r["forklaring"].strip, "linjer" => linjer }
      end.sort_by { |r| [r["votering"]["datum"], r["votering"]["id"]] }
      ordning = @partier.keys
      d["rader"] = rader
      d["kolumner"] = rader.flat_map { |r| r["linjer"].keys }.uniq.sort_by { |k| [ordning.index(k) || 99, k] }
      d["description"] ||= d["beskrivning"]
      exempel!(doc)
    end

    def exempel!(doc)
      return unless doc.data["exempel"]
      doc.data["sitemap"] = false # påhittat innehåll indexeras inte
    end

    def voteringsvyer
      @refererad.each do |vid, docs|
        vot = @idx[vid]
        page = Jekyll::PageWithoutAFile.new(@site, @site.source, "votering/#{vid.downcase}", "index.html")
        rubrik = Fallfrukt.text?(vot["rubrik"]) ? vot["rubrik"] : vot["titel"]
        page.data.merge!(
          "layout" => "votering",
          "title" => "#{rubrik} – votering #{vot['rm']}:#{vot['beteckning']}",
          "description" => "Hur partierna röstade #{vot['datum']} om #{rubrik} (#{vot['beteckning']}). Utskottets förslag och utfall per parti.",
          "votering" => vot,
          "linjer" => vot["utfall"].to_h { |k, u| [k, Fallfrukt.partilinje(u)] },
          "refererad_av" => docs.map { |d| { "title" => d.data["title"], "url" => d.url, "exempel" => d.data["exempel"] == true } },
          "sitemap" => docs.all? { |d| d.data["exempel"] == true } ? false : nil
        )
        page.data.delete("sitemap") if page.data["sitemap"].nil?
        @site.pages << page
      end
    end
  end
end

# Bildsitemap (sitemap-bilder.xml) och kontroll att varje sida, bild och fil
# finns i en sitemap. Sidorna listas av jekyll-sitemap i sitemap.xml; här
# läggs bilderna till och bygget fälls om något saknas.
require "cgi"
require "set"

module Fallfrukt
  module Sitemap
    NAMN = "sitemap-bilder.xml"
    BILD = /\.(svg|webp|avif|png|jpe?g|gif)\z/i
    # Filer som inte är innehåll: ikonen i webbläsarfliken.
    UNDANTAG = %w[/favicon.svg].freeze
    # Sidor som inte hör hemma i en sitemap.
    UTAN_SITEMAP = %w[/404.html].freeze

    class Generator < Jekyll::Generator
      priority :lowest

      def generate(site)
        page = Jekyll::PageWithoutAFile.new(site, site.source, "", NAMN)
        page.data["layout"] = nil
        page.data["sitemap"] = false
        page.content = ""
        site.pages << page
      end
    end

    def self.bas(site)
      site.config["url"].to_s.chomp("/") + site.baseurl.to_s
    end

    def self.html_sidor(site)
      (site.pages + site.documents).select do |p|
        p.output_ext == ".html" && (!p.respond_to?(:write?) || p.write?)
      end
    end

    def self.bildkarta(sidor, bas)
      sidor.each_with_object({}) do |p, karta|
        srcs = p.output.to_s.scan(/<img\b[^>]*?\bsrc="([^"]+)"/i).flatten
        srcs = srcs.map { |s| CGI.unescapeHTML(s) }.map { |s| s.start_with?("/") ? bas + s : s }.uniq.sort
        karta[bas + p.url] = srcs unless srcs.empty?
      end
    end

    def self.xml(karta)
      rader = karta.sort.map do |sida, bilder|
        bild = bilder.map { |b| "    <image:image><image:loc>#{CGI.escapeHTML(b)}</image:loc></image:image>\n" }.join
        "  <url>\n    <loc>#{CGI.escapeHTML(sida)}</loc>\n#{bild}  </url>\n"
      end
      %(<?xml version="1.0" encoding="UTF-8"?>\n) +
        %(<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">\n) +
        rader.join + "</urlset>\n"
    end

    Jekyll::Hooks.register :site, :post_render do |site|
      bas = Sitemap.bas(site)
      sidor = Sitemap.html_sidor(site)
      fel = []

      sparrade = sidor.select { |p| p.data["sitemap"] == false && !UTAN_SITEMAP.include?(p.url) }
      fel.concat(sparrade.map { |p| "#{p.url} är undantagen från sitemapen (sitemap: false)" })

      karta = Sitemap.bildkarta(sidor.reject { |p| UTAN_SITEMAP.include?(p.url) }, bas)
      site.pages.find { |p| p.name == NAMN && p.dir == "/" }.output = Sitemap.xml(karta)

      huvud = site.pages.find { |p| p.url == "/sitemap.xml" }
      raise Fel, "sitemap.xml saknas" unless huvud
      locs = huvud.output.scan(%r{<loc>([^<]+)</loc>}).flatten.map { |l| CGI.unescapeHTML(l) }.to_set

      sidor.each do |p|
        next if UTAN_SITEMAP.include?(p.url)
        fel << "#{p.url} saknas i sitemap.xml" unless locs.include?(bas + p.url)
      end

      bilder = karta.values.flatten.to_set
      site.static_files.each do |f|
        next if UNDANTAG.include?(f.url) || !f.write?
        url = bas + f.url
        if f.url =~ BILD
          fel << "bilden #{f.url} visas inte på någon sida i sitemapen" unless bilder.include?(url)
        elsif f.extname == ".pdf"
          fel << "#{f.url} saknas i sitemap.xml" unless locs.include?(url)
        end
      end

      raise Fel, "Sitemap:\n  " + fel.join("\n  ") unless fel.empty?
      Jekyll.logger.info "Sitemap:", "#{locs.size} sidor, #{bilder.size} bilder på #{karta.size} sidor"
    end
  end
end

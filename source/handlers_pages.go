package main

import (
	"html/template"
 "strconv"
	"log"
	"net/http"
	"os"
	"strings"
 "time"
)

type PageHandler struct {
	cfg      Config
	renderer *TemplateRenderer
}

func NewPageHandler(cfg Config, renderer *TemplateRenderer) *PageHandler {
	return &PageHandler{
		cfg:      cfg,
		renderer: renderer,
	}
}

func (h *PageHandler) LandingFI(w http.ResponseWriter, r *http.Request) {
	h.serveLanding(w, r, "fi")
}

func (h *PageHandler) LandingEN(w http.ResponseWriter, r *http.Request) {
	h.serveLanding(w, r, "en")
}

func (h *PageHandler) ThankYouFI(w http.ResponseWriter, r *http.Request) {
	h.serveThankYou(w, r, "fi")
}

func (h *PageHandler) ThankYouEN(w http.ResponseWriter, r *http.Request) {
	h.serveThankYou(w, r, "en")
}

func (h *PageHandler) Privacy(w http.ResponseWriter, r *http.Request) {
	lang := detectPrivacyLang(r, h.cfg.DefaultLanguage)
	h.servePrivacy(w, r, lang)
}

func (h *PageHandler) Robots(w http.ResponseWriter, r *http.Request) {
	settings, err := loadSiteSettings(r.Context(), h.cfg)
	settings = liikkuvaSettings(settings)
	if err == nil && strings.TrimSpace(settings.RobotsTXT) != "" {
		content := strings.ReplaceAll(strings.TrimSpace(settings.RobotsTXT), "{{SITE_URL}}", strings.TrimRight(h.cfg.SiteURL, "/"))
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(content))
		return
	}

	fileBytes, err := os.ReadFile("static/robots.txt")
	if err != nil {
		content := fallbackRobotsTXT(h.cfg.SiteURL)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(content))
		return
	}

	content := strings.ReplaceAll(string(fileBytes), "{{SITE_URL}}", strings.TrimRight(h.cfg.SiteURL, "/"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(content))
}

func (h *PageHandler) Sitemap(w http.ResponseWriter, r *http.Request) {
	fileBytes, err := os.ReadFile("static/sitemap.xml")
	if err!=nil {fileBytes=[]byte(fallbackSitemapXML(h.cfg.SiteURL))}
    content:=strings.ReplaceAll(string(fileBytes),"{{SITE_URL}}",strings.TrimRight(h.cfg.SiteURL,"/"))
    settings,err:=loadSiteSettings(r.Context(),h.cfg)
    if err!=nil {http.Error(w,"Sitemap temporarily unavailable",503);return}
    var entries strings.Builder
    for _,p:=range serviceCatalog(settings) {
        if p.NoIndex || (p.CanonicalPath!="" && p.CanonicalPath!=p.Path) {
            content=strings.Replace(content,"<url><loc>https://"+liikkuvaDomain+p.Path+"</loc></url>","",1)
            continue
        }
        if p.Published && extraServicePath.MatchString(p.Path) {entries.WriteString("<url><loc>https://"+liikkuvaDomain+p.Path+"</loc></url>")}
    }
    content=strings.Replace(content,"</urlset>",entries.String()+"</urlset>",1)
    w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(content))
}

func assetOrFallback(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value != "" {
		return value
	}
	return fallback
}

func faviconURLs(settings SiteSettings) (string, string, string, string, string) {
	return assetOrFallback(settings.FaviconSVGURL, "/static/img/favicon.svg?v=20260327b"),
		assetOrFallback(settings.Favicon32URL, "/static/img/favicon-32x32.png?v=20260327b"),
		assetOrFallback(settings.Favicon16URL, "/static/img/favicon-16x16.png?v=20260327b"),
		assetOrFallback(settings.FaviconICOURL, "/static/img/favicon.ico?v=20260327b"),
		assetOrFallback(settings.AppleTouchIconURL, "/static/img/apple-touch-icon.png?v=20260327b")
}

func consentModeEnabled(settings SiteSettings) bool {
	return strings.TrimSpace(settings.GA4MeasurementID) != "" ||
		strings.TrimSpace(settings.GoogleAdsTagID) != "" ||
		strings.TrimSpace(settings.MetaPixelID) != "" ||
		strings.TrimSpace(settings.LinkedInPartnerID) != "" ||
		strings.TrimSpace(settings.TikTokPixelID) != ""
}

func primaryGoogleTagID(settings SiteSettings) string {
	if value := strings.TrimSpace(settings.GA4MeasurementID); value != "" {
		return value
	}
	return strings.TrimSpace(settings.GoogleAdsTagID)
}

func detectPrivacyLang(r *http.Request, fallback string) string {
	lang := strings.TrimSpace(r.URL.Query().Get("lang"))
	if lang == "fi" || lang == "en" {
		return lang
	}
	return fallback
}

func landingPathByLang(lang string) string {
	if lang == "en" {
		return "/en"
	}
	return "/"
}

func fallbackRobotsTXT(siteURL string) string {
	baseURL := strings.TrimRight(siteURL, "/")
	return "User-agent: *\nAllow: /\n\nSitemap: " + baseURL + "/sitemap.xml\n"
}

func fallbackSitemapXML(siteURL string) string {
	content := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	for _, path := range []string{"/", "/en", "/hinnasto", "/palvelualue", "/vikadiagnostiikka", "/auton-korjaus-kotona", "/auto-ei-kaynnisty", "/akun-vaihto"} {
		content += "<url><loc>https://" + liikkuvaDomain + path + "</loc></url>"
	}
	return content + "</urlset>"
}

func (h *PageHandler) serveLanding(w http.ResponseWriter, r *http.Request, lang string) {
	texts := getLandingTexts(lang)
	content := getLandingContent(lang)

	seoDefaults := liikkuvaSettings(SiteSettings{})
	pageTitle, metaDescription := seoDefaults.LandingSEOTitleEN, seoDefaults.LandingSEODescriptionEN
	if lang == "fi" {
		pageTitle = seoDefaults.LandingSEOTitleFI
		metaDescription = seoDefaults.LandingSEODescriptionFI
	}
	robotsMeta := "index, follow"

	settings, err := loadSiteSettings(r.Context(), h.cfg)
	settings = liikkuvaSettings(settings)
	if err != nil {
		log.Printf("loadSiteSettings warning: %v", err)
	} else {
		content = applySiteSettingsToContent(content, settings, lang)
		pageTitle, metaDescription, robotsMeta = applyLandingPageSEO(pageTitle, metaDescription, robotsMeta, settings, lang)
	}

	if strings.TrimSpace(h.cfg.FirestoreProjectID) != "" {
		reviewRecords, reviewErr := listApprovedReviewRecords(r.Context(), h.cfg, lang, 12)
		if reviewErr != nil {
			log.Printf("load approved reviews warning: %v", reviewErr)
		} else if reviewCards := approvedReviewCards(reviewRecords, lang, 12); len(reviewCards) > 0 {
			content.Testimonials.Items = append(reviewCards, content.Testimonials.Items...)
		}
	}

	// Public SEO launch deliberately replaces the legacy stored noindex value.
	robotsMeta = liikkuvaLandingRobots(r)
	pageURL := "https://" + liikkuvaDomain + landingPathByLang(lang)
	alternateFI := strings.TrimRight(h.cfg.SiteURL, "/") + landingPathByLang("fi")
	alternateEN := strings.TrimRight(h.cfg.SiteURL, "/") + landingPathByLang("en")
	faviconSVGURL, favicon32URL, favicon16URL, faviconICOURL, appleTouchIconURL := faviconURLs(settings)

	data := LandingPageData{
		Lang:                         texts["LANG"],
		PageTitle:                    pageTitle,
		MetaDescription:              metaDescription,
		RobotsMeta:                   robotsMeta,
		CanonicalURL:                 pageURL,
		HrefLangFI:                   alternateFI,
		HrefLangEN:                   alternateEN,
		OGTitle:                      pageTitle,
		OGDescription:                metaDescription,
		OGURL:                        pageURL,
		FaviconSVGURL:                faviconSVGURL,
		Favicon32URL:                 favicon32URL,
		Favicon16URL:                 favicon16URL,
		FaviconICOURL:                faviconICOURL,
		AppleTouchIconURL:            appleTouchIconURL,
		EnableConsentMode:            consentModeEnabled(settings),
		PrimaryGoogleTagID:           primaryGoogleTagID(settings),
		GA4MeasurementID:             strings.TrimSpace(settings.GA4MeasurementID),
		GoogleAdsTagID:               strings.TrimSpace(settings.GoogleAdsTagID),
		GoogleAdsLeadConversionLabel: strings.TrimSpace(settings.GoogleAdsLeadConversionLabel),
		MetaPixelID:                  strings.TrimSpace(settings.MetaPixelID),
		LinkedInPartnerID:            strings.TrimSpace(settings.LinkedInPartnerID),
		LinkedInLeadConversionID:     strings.TrimSpace(settings.LinkedInLeadConversionID),
		TikTokPixelID:                strings.TrimSpace(settings.TikTokPixelID),
		HeroStyleVars:                template.CSS(buildHeroStyleVars(settings)),
		HeroSceneImageStyle:          template.CSS(buildHeroSceneImageStyle(settings)),
		HeroPersonLayerStyle:         template.CSS(buildHeroPersonLayerStyle(settings)),
		HeroPersonImageStyle:         template.CSS(buildHeroPersonImageStyle(settings)),
		AreasStyleVars:               template.CSS(buildAreasStyleVars(settings)),
		AreasMapImageStyle:           template.CSS(buildAreasMapImageStyle(settings)),
		ServiceImageStyle:            template.CSS(buildServiceImageStyle(settings)),

		HeroTitle:    content.Hero.Title,
		HeroSubtitle: content.Hero.Subtitle,
		FormTitle:    content.Form.Title,

		LabelName:        content.Form.LabelName,
		LabelPhone:       content.Form.LabelPhone,
		LabelEmail:       content.Form.LabelEmail,
		LabelAddress:     content.Form.LabelAddress,
		LabelAddressHint: content.Form.LabelAddressHint,
		LabelCar:         content.Form.LabelCar,
		LabelMessage:     content.Form.LabelMessage,

		PlaceholderName:        content.Form.PlaceholderName,
		PlaceholderPhone:       content.Form.PlaceholderPhone,
		PlaceholderEmail:       content.Form.PlaceholderEmail,
		PlaceholderAddress:     content.Form.PlaceholderAddress,
		PlaceholderAddressHint: content.Form.PlaceholderAddressHint,
		PlaceholderCar:         content.Form.PlaceholderCar,
		PlaceholderMessage:     content.Form.PlaceholderMessage,

		ButtonSubmit:   content.Form.SubmitButton,
		SuccessMessage: content.Form.SuccessMessage,
		ErrorMessage:   content.Form.ErrorMessage,
		LanguageValue:  lang,

		Content: content,
	}

	for _,p:=range serviceCatalog(settings) {if p.Published && p.Language==lang && extraServicePath.MatchString(p.Path) && p.Path!=r.URL.Path {data.ExtraServiceLinks=append(data.ExtraServiceLinks,p)}}
    if settings.ExitEnabled {
        data.ExitUntil = campaignDeadline(settings.ExitDate)
        if data.ExitUntil > time.Now().Unix() {
            data.ExitTitle = settings.ExitTitleFI
            if lang == "en" { data.ExitTitle = settings.ExitTitleEN }
        }
    }
    path:=r.URL.Path
    preview:=path=="/admin/seo/preview"
    if preview {path=r.URL.Query().Get("path");data.RobotsMeta="noindex, nofollow";data.EnableConsentMode=false;data.ExitTitle="";data.EditorPreview=true}
    if liikkuvaSEOPath(path) || extraServicePath.MatchString(path) {
        var found bool
        for _,page:=range serviceCatalog(settings) {
            if (preview || page.Published) && page.Path==path { configureServicePage(&data,page,page.Path)
                if path == "/palvelut/auton-oven-avaus" || path == "/en/services/car-door-unlocking" {
                    quote := "Hinta pyynnöstä"
                    if lang == "en" { quote = "Request a quote" }
                    if settings.UnlockFromEUR > 0 {
                        amount := strconv.Itoa(settings.UnlockFromEUR)
                        quote = "Auton oven avaus ja käynti alk. " + amount + " € (sis. verot)"
                        if lang == "en" { quote = "Unlocking including call-out from €" + amount + " (tax included)" }
                    }
                    data.Content.Hero.Points = []string{quote}
                }
                for _,other:=range serviceCatalog(settings) {
                    if other.Path==page.TranslationPath && other.TranslationPath==page.Path && other.Language!=page.Language && other.Published && !other.NoIndex && !page.NoIndex {
                        data.HasTranslation=true
                        data.HrefLangFI="https://"+liikkuvaDomain+page.Path
                        data.HrefLangEN="https://"+liikkuvaDomain+other.Path
                        if lang=="en" {data.HrefLangFI,data.HrefLangEN=data.HrefLangEN,data.HrefLangFI}
                    }
                }
                found=true;break }
        }
        if !found {http.NotFound(w,r);return}
    }
    _,cssErr:=os.Stat("static/css/landing-release.css")
    data.BundledLandingCSS=cssErr==nil
    if strings.Split(data.Content.Hero.BackgroundURL,"?")[0]=="/static/img/mobile-mechanic-v2.png" {
        _,imageErr:=os.Stat("static/img/landing-v2/hero-1536.webp")
        data.ResponsiveHero=imageErr==nil
    }
    if data.ServicePage!=nil && data.ServicePage.Layout!="" {
        w.Header().Set("Content-Type","text/html; charset=utf-8")
        if err:=h.renderer.renderOrderedServicePage(w,data);err!=nil {http.Error(w,"Unable to render page",500)}
        return
    }
    if err := h.renderer.renderLanding(w, data); err != nil {
		http.Error(w, "failed to render landing", http.StatusInternalServerError)
		return
	}
}

func (h *PageHandler) serveThankYou(w http.ResponseWriter, r *http.Request, lang string) {
	texts := getThankYouTexts(lang)
	landingContent := getLandingContent(lang)
	footerContent := landingContent.Footer
	siteName := landingContent.SiteName

	settings, err := loadSiteSettings(r.Context(), h.cfg)
	settings = liikkuvaSettings(settings)
	if err != nil {
		log.Printf("loadSiteSettings warning: %v", err)
	} else {
		texts = applyThankYouSettingsToTexts(texts, settings, lang)
		landingContent = applySiteSettingsToContent(landingContent, settings, lang)
		footerContent = landingContent.Footer
		siteName = landingContent.SiteName
	}

	pageURL := strings.TrimRight(h.cfg.SiteURL, "/") + "/thank-you-" + lang
	alternateFI := strings.TrimRight(h.cfg.SiteURL, "/") + "/thank-you-fi"
	alternateEN := strings.TrimRight(h.cfg.SiteURL, "/") + "/thank-you-en"
	faviconSVGURL, favicon32URL, favicon16URL, faviconICOURL, appleTouchIconURL := faviconURLs(settings)

	data := ThankYouPageData{
		Lang:                         texts["LANG"],
		PageTitle:                    texts["PAGE_TITLE"],
		MetaDescription:              texts["META_DESCRIPTION"],
		RobotsMeta:                   texts["ROBOTS_META"],
		CanonicalURL:                 pageURL,
		SiteName:                     siteName,
		Footer:                       footerContent,
		HrefLangFI:                   alternateFI,
		HrefLangEN:                   alternateEN,
		OGTitle:                      texts["PAGE_TITLE"],
		OGDescription:                texts["META_DESCRIPTION"],
		OGURL:                        pageURL,
		LogoURL:                      assetOrFallback(settings.LogoURL, "/static/img/logo-white.png?v=20260327b"),
		FaviconSVGURL:                faviconSVGURL,
		Favicon32URL:                 favicon32URL,
		Favicon16URL:                 favicon16URL,
		FaviconICOURL:                faviconICOURL,
		AppleTouchIconURL:            appleTouchIconURL,
		EnableConsentMode:            consentModeEnabled(settings),
		PrimaryGoogleTagID:           primaryGoogleTagID(settings),
		GA4MeasurementID:             strings.TrimSpace(settings.GA4MeasurementID),
		GoogleAdsTagID:               strings.TrimSpace(settings.GoogleAdsTagID),
		GoogleAdsLeadConversionLabel: strings.TrimSpace(settings.GoogleAdsLeadConversionLabel),
		MetaPixelID:                  strings.TrimSpace(settings.MetaPixelID),
		LinkedInPartnerID:            strings.TrimSpace(settings.LinkedInPartnerID),
		LinkedInLeadConversionID:     strings.TrimSpace(settings.LinkedInLeadConversionID),
		TikTokPixelID:                strings.TrimSpace(settings.TikTokPixelID),
		ThankYouTitle:                texts["THANKYOU_TITLE"],
		ThankYouText:                 liikkuvaPriceText(texts["THANKYOU_TEXT"], settings),
		ThankYouButton:               texts["THANKYOU_BUTTON"],
		ThankYouButtonURL:            texts["THANKYOU_BUTTON_URL"],
		InstagramURL:                 thankYouInstagramURL(settings.InstagramURL),
		InstagramTitle:               texts["INSTAGRAM_TITLE"],
		InstagramText:                texts["INSTAGRAM_TEXT"],
		InstagramButton:              texts["INSTAGRAM_BUTTON"],
		EmailTitle:                   texts["EMAIL_TITLE"],
		EmailText:                    texts["EMAIL_TEXT"],
		ContactEmail:                 thankYouContactEmail(settings.ServiceEmail),
		VisitPriceEUR:                liikkuvaVisitFee(settings),
	}

	if err := h.renderer.renderThankYou(w, data); err != nil {
		http.Error(w, "failed to render thankyou", http.StatusInternalServerError)
		return
	}
}

func (h *PageHandler) servePrivacy(w http.ResponseWriter, r *http.Request, lang string) {
	texts := getPrivacyTexts(lang)

	settings, err := loadSiteSettings(r.Context(), h.cfg)
	settings = liikkuvaSettings(settings)
	if err != nil {
		log.Printf("loadSiteSettings warning: %v", err)
	} else {
		texts = applyPrivacySettingsToTexts(texts, settings, lang)
	}

	pageURL := strings.TrimRight(h.cfg.SiteURL, "/") + "/privacy"
	if lang == "en" {
		pageURL += "?lang=en"
	}
	alternateFI := strings.TrimRight(h.cfg.SiteURL, "/") + "/privacy?lang=fi"
	alternateEN := strings.TrimRight(h.cfg.SiteURL, "/") + "/privacy?lang=en"
	faviconSVGURL, favicon32URL, favicon16URL, faviconICOURL, appleTouchIconURL := faviconURLs(settings)

	data := PrivacyPageData{
		Lang:                         texts["LANG"],
		PageTitle:                    texts["PAGE_TITLE"],
		MetaDescription:              texts["META_DESCRIPTION"],
		RobotsMeta:                   texts["ROBOTS_META"],
		CanonicalURL:                 pageURL,
		HrefLangFI:                   alternateFI,
		HrefLangEN:                   alternateEN,
		OGTitle:                      texts["PAGE_TITLE"],
		OGDescription:                texts["META_DESCRIPTION"],
		OGURL:                        pageURL,
		LogoURL:                      assetOrFallback(settings.LogoURL, "/static/img/logo-white.png?v=20260327b"),
		FaviconSVGURL:                faviconSVGURL,
		Favicon32URL:                 favicon32URL,
		Favicon16URL:                 favicon16URL,
		FaviconICOURL:                faviconICOURL,
		AppleTouchIconURL:            appleTouchIconURL,
		EnableConsentMode:            consentModeEnabled(settings),
		PrimaryGoogleTagID:           primaryGoogleTagID(settings),
		GA4MeasurementID:             strings.TrimSpace(settings.GA4MeasurementID),
		GoogleAdsTagID:               strings.TrimSpace(settings.GoogleAdsTagID),
		GoogleAdsLeadConversionLabel: strings.TrimSpace(settings.GoogleAdsLeadConversionLabel),
		MetaPixelID:                  strings.TrimSpace(settings.MetaPixelID),
		LinkedInPartnerID:            strings.TrimSpace(settings.LinkedInPartnerID),
		LinkedInLeadConversionID:     strings.TrimSpace(settings.LinkedInLeadConversionID),
		TikTokPixelID:                strings.TrimSpace(settings.TikTokPixelID),
		PrivacyTitle:                 texts["PRIVACY_TITLE"],
		PrivacyIntro:                 texts["PRIVACY_INTRO"],
		Section1Title:                texts["SECTION_1_TITLE"],
		Section1Text:                 texts["SECTION_1_TEXT"],
		Section2Title:                texts["SECTION_2_TITLE"],
		Section2Text:                 texts["SECTION_2_TEXT"],
		Section3Title:                texts["SECTION_3_TITLE"],
		Section3Text:                 texts["SECTION_3_TEXT"],
		Section4Title:                texts["SECTION_4_TITLE"],
		Section4Text:                 texts["SECTION_4_TEXT"],
		Section5Title:                texts["SECTION_5_TITLE"],
		Section5Text:                 texts["SECTION_5_TEXT"],
	}

	if err := h.renderer.renderPrivacy(w, data); err != nil {
		http.Error(w, "failed to render privacy", http.StatusInternalServerError)
		return
	}
}

package blog

import (
	"strings"
	"testing"
)

func TestHomeWebring(t *testing.T) {
	b := newBrowser(testApp(t))
	const ring = "https://dionisiubrovka.github.io/russian-creators-webring/"
	for lang, label := range map[string]string{"ru": "Предыдущий сайт", "en": "Previous site"} {
		page := languageGet(b, "/", lang).Body.String()
		_, footer, _ := strings.Cut(page, "<footer ")
		footer, _, _ = strings.Cut(footer, "</footer>")
		_, belowLinks, found := strings.Cut(footer, `class="footer-share"`)
		_, card, hasCard := strings.Cut(belowLinks, `id="webring-heading"`)
		if !found || !hasCard {
			t.Errorf("%s: expected the web ring below the footer links", lang)
		}
		if strings.Contains(card, "<h2") || !strings.Contains(card, `aria-label="Russian Creators Web Ring"`) {
			t.Errorf("%s: expected named ring navigation without a heading", lang)
		}
		for _, suffix := range []string{"m1ndstr3am/previous/", "", "m1ndstr3am/next/"} {
			if strings.Count(page, `href="`+ring+suffix+`"`) != 1 {
				t.Errorf("%s: expected one ring link to %q", lang, suffix)
			}
		}
		if !strings.Contains(page, `aria-label="`+label+`"`) {
			t.Errorf("%s: missing localized arrow label", lang)
		}
	}
	for _, path := range []string{"/?page=2", "/notes/", "/?q=example"} {
		if strings.Contains(b.request("GET", path, nil).Body.String(), ring) {
			t.Errorf("unexpected ring on %s", path)
		}
	}
	badge := b.request("GET", "/static/rcwr-button.gif", nil)
	if badge.Code != 200 || badge.Header().Get("Content-Type") != "image/gif" {
		t.Errorf("badge response: %d %s", badge.Code, badge.Header().Get("Content-Type"))
	}
}

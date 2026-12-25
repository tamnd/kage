package clone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestConfigCookieHeader(t *testing.T) {
	cases := []struct {
		name    string
		cookies []Cookie
		want    string
	}{
		{"none", nil, ""},
		{"one", []Cookie{{Name: "session", Value: "abc"}}, "session=abc"},
		{"many", []Cookie{{Name: "a", Value: "1"}, {Name: "b", Value: "2"}}, "a=1; b=2"},
		{"skips empty name", []Cookie{{Name: "", Value: "x"}, {Name: "a", Value: "1"}}, "a=1"},
		{"empty value kept", []Cookie{{Name: "a", Value: ""}}, "a="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Config{Cookies: tc.cookies}).CookieHeader(); got != tc.want {
				t.Errorf("CookieHeader() = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestFetchSitemapSendsCookie(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`<urlset><url><loc>https://x/</loc></url></urlset>`))
	}))
	defer srv.Close()

	locs, _ := fetchSitemap(context.Background(), srv.Client(), "kage-test", "session=abc", srv.URL+"/sitemap.xml")
	if got != "session=abc" {
		t.Errorf("Cookie header = %q; want %q", got, "session=abc")
	}
	if len(locs) != 1 || locs[0] != "https://x/" {
		t.Errorf("locs = %v; want [https://x/]", locs)
	}
}

func TestCookieHeaderForScope(t *testing.T) {
	seed, _ := url.Parse("https://www.example.com/")
	cfg := DefaultConfig()
	cfg.Cookies = []Cookie{{Name: "session", Value: "abc"}}
	c := New(seed, cfg, nil)
	cases := map[string]string{
		"https://www.example.com/page":       "session=abc",
		"https://cdn.www.example.com/x":      "", // subdomain: still not the seed host
		"https://example.com/page":           "", // parent: Chrome would not send it either
		"https://api.example.com/page":       "", // sibling subdomain
		"http://www.example.com/page":        "", // https seed: no plaintext
		"https://www.example.com.evil.test/": "",
	}
	for raw, want := range cases {
		u, _ := url.Parse(raw)
		if got := c.cookieHeaderFor(u); got != want {
			t.Errorf("cookieHeaderFor(%q) = %q; want %q", raw, got, want)
		}
	}
}

// robots.txt may advertise a sitemap on another host; that host must not
// receive the seed's session cookie, though its URLs are still collected.
func TestCollectSitemapsWithholdsCookieOffDomain(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`<urlset><url><loc>https://example.com/</loc></url></urlset>`))
	}))
	defer srv.Close()

	seed, _ := url.Parse("https://example.com/")
	cfg := DefaultConfig()
	cfg.Cookies = []Cookie{{Name: "session", Value: "abc"}}
	c := New(seed, cfg, nil)

	locs := collectSitemaps(context.Background(), srv.Client(), "kage-test", c.cookieHeaderFor, []string{srv.URL + "/sitemap.xml"})
	if got != "" {
		t.Errorf("off-domain sitemap received Cookie %q; want none", got)
	}
	if len(locs) != 1 {
		t.Errorf("locs = %v; want the one advertised URL still collected", locs)
	}
}

// A sitemap index on the seed host may point at a child sitemap on another
// host. The cookie decision is per URL, so the child is fetched without it
// even though the index itself was in scope.
func TestCollectSitemapsWithholdsCookieFromExternalChild(t *testing.T) {
	var childCookie string
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		childCookie = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`<urlset><url><loc>https://example.com/a</loc></url></urlset>`))
	}))
	defer child.Close()

	var indexCookie string
	index := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		indexCookie = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`<sitemapindex><sitemap><loc>` + child.URL + `/child.xml</loc></sitemap></sitemapindex>`))
	}))
	defer index.Close()

	indexURL, _ := url.Parse(index.URL)
	cookieFor := func(u *url.URL) string {
		if u.Host == indexURL.Host { // the seed host, for this test
			return "session=abc"
		}
		return ""
	}
	locs := collectSitemaps(context.Background(), index.Client(), "kage-test", cookieFor, []string{index.URL + "/sitemap.xml"})
	if indexCookie != "session=abc" {
		t.Errorf("index sitemap Cookie = %q; want it sent to the seed host", indexCookie)
	}
	if childCookie != "" {
		t.Errorf("external child sitemap received Cookie %q; want none", childCookie)
	}
	if len(locs) != 1 {
		t.Errorf("locs = %v; want the child's URL still collected", locs)
	}
}

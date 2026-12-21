package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSiteNameSetsPageTitleAndManifest(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"  Shop <&> \"Home\"  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	var got struct{ Name string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Name != `Shop <&> "Home"` {
		t.Fatalf("PUT body %s (%v)", rec.Body, err)
	}

	page := f.do(t, "GET", "/", "", nil).Body.String()
	for _, want := range []string{
		`<title>Shop &lt;&amp;&gt; &#34;Home&#34;</title>`,
		`<meta name="apple-mobile-web-app-title" content="Shop &lt;&amp;&gt; &#34;Home&#34;" />`,
		`src="/assets/index-Test123.js"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s:\n%s", want, page)
		}
	}

	rec = f.do(t, "GET", "/manifest.webmanifest", "", nil)
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("manifest %s: %v", rec.Body, err)
	}
	if m["name"] != `Shop <&> "Home"` || m["short_name"] != "CCTV" || m["display"] != "standalone" {
		t.Errorf("manifest = %v", m)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/manifest+json" {
		t.Errorf("manifest Content-Type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("manifest Cache-Control %q, want no-cache", cc)
	}
}

func TestSiteNameBlankResetsToDefault(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Shop"}`)
	rec := f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":""}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"CCTV Viewer"`) {
		t.Fatalf("PUT blank: %d %s", rec.Code, rec.Body)
	}
	if page := f.do(t, "GET", "/", "", nil).Body.String(); page != indexHTML {
		t.Errorf("page = %q, want the default page", page)
	}
}

func TestSiteNameRejectsBadNames(t *testing.T) {
	f := newFixture(t)
	for _, body := range []string{`{"name":"` + strings.Repeat("x", 41) + `"}`, `{"name":"a\nb"}`} {
		rec := f.send(t, opt{}, "PUT", "/api/settings/site", body)
		if rec.Code != http.StatusBadRequest || errBody(t, rec)["field"] != "name" {
			t.Errorf("PUT %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if f.site.Name() != "CCTV Viewer" {
		t.Errorf("name changed to %q", f.site.Name())
	}
}

func TestSiteNameNeedsSessionAndHomeNetwork(t *testing.T) {
	f := newFixture(t)
	if rec := f.send(t, opt{noCookie: true}, "PUT", "/api/settings/site", `{"name":"X"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d", rec.Code)
	}
	if rec := f.send(t, opt{from: "192.168.20.5:1"}, "PUT", "/api/settings/site", `{"name":"X"}`); rec.Code != http.StatusForbidden {
		t.Errorf("IoT network: %d", rec.Code)
	}
	if f.site.Name() != "CCTV Viewer" {
		t.Errorf("name changed to %q", f.site.Name())
	}
}

func TestPublicNameTitlesThePublicPageOnly(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Home","publicName":" Store <Front> "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	var got struct{ Name, PublicName string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Name != "Home" || got.PublicName != "Store <Front>" {
		t.Fatalf("PUT body %s (%v)", rec.Body, err)
	}
	if page := f.do(t, "GET", "/", "", nil).Body.String(); !strings.Contains(page, "<title>Home</title>") {
		t.Errorf("/ page:\n%s", page)
	}
	for _, p := range []string{"/public", "/public/"} {
		page := f.do(t, "GET", p, "", nil).Body.String()
		for _, want := range []string{
			`<title>Store &lt;Front&gt;</title>`,
			`<meta name="apple-mobile-web-app-title" content="Store &lt;Front&gt;" />`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s lacks %s:\n%s", p, want, page)
			}
		}
	}
	if b := f.do(t, "GET", "/manifest.webmanifest", "", nil).Body.String(); !strings.Contains(b, `"name": "Home"`) {
		t.Errorf("manifest %s", b)
	}
}

func TestPublicPageUsesTheSiteNameWhenNoPublicName(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Home","publicName":""}`)
	if page := f.do(t, "GET", "/public", "", nil).Body.String(); !strings.Contains(page, "<title>Home</title>") {
		t.Errorf("/public page:\n%s", page)
	}
}

func TestSiteNamePutWithoutPublicNameKeepsIt(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Home","publicName":"Store"}`)
	if rec := f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"House"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if f.site.Name() != "House" || f.site.PublicName() != "Store" {
		t.Errorf("names = %q / %q", f.site.Name(), f.site.PublicName())
	}
}

func TestSiteNamesGet(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Home","publicName":"Store"}`)
	rec := f.send(t, opt{}, "GET", "/api/settings/site", "")
	var got struct{ Name, PublicName string }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Name != "Home" || got.PublicName != "Store" {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{noCookie: true}, "GET", "/api/settings/site", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d", rec.Code)
	}
}

func TestSiteNameRejectsABadPublicName(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "PUT", "/api/settings/site", `{"name":"Home","publicName":"`+strings.Repeat("x", 41)+`"}`)
	if rec.Code != http.StatusBadRequest || errBody(t, rec)["field"] != "publicName" {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if f.site.Name() != "CCTV Viewer" {
		t.Errorf("name changed to %q", f.site.Name())
	}
}

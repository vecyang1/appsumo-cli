package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vecyang1/appsumo-cli/internal/cli"
)

func TestCLIDealsWatchAddListRemove(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "appsumo.db")
	opts := cli.Options{DBPath: dbPath}

	err := runCLIExpectingError(t, opts, "deals", "watch", "add")
	if err == nil || !strings.Contains(err.Error(), "--import-csv") {
		t.Fatalf("expected error naming --import-csv, got %v", err)
	}

	addOut := runCLI(t, opts, "deals", "watch", "add", "flipbooklets", "https://appsumo.com/products/taku/#overview", "--notify", "--note", "tracked tool", "--json")
	var addResp struct {
		Added int `json:"added"`
		Deals []struct {
			Slug              string `json:"slug"`
			URL               string `json:"url"`
			NotifyWhenInStock bool   `json:"notify_when_in_stock"`
		} `json:"deals"`
	}
	if err := json.Unmarshal([]byte(addOut), &addResp); err != nil {
		t.Fatalf("unmarshal add json: %v\n%s", err, addOut)
	}
	if addResp.Added != 2 || len(addResp.Deals) != 2 {
		t.Fatalf("expected 2 added deals, got %+v", addResp)
	}

	listOut := runCLI(t, opts, "deals", "watch", "list", "--json")
	var listResp struct {
		Count int `json:"count"`
		Deals []struct {
			Slug              string `json:"slug"`
			Note              string `json:"note"`
			NotifyWhenInStock bool   `json:"notify_when_in_stock"`
		} `json:"deals"`
	}
	if err := json.Unmarshal([]byte(listOut), &listResp); err != nil {
		t.Fatalf("unmarshal list json: %v\n%s", err, listOut)
	}
	if listResp.Count != 2 || listResp.Deals[0].Slug != "flipbooklets" || listResp.Deals[1].Slug != "taku" {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	rmOut := runCLI(t, opts, "deals", "watch", "remove", "https://appsumo.com/products/taku/", "--json")
	if !strings.Contains(rmOut, `"removed": true`) || !strings.Contains(rmOut, `"slug": "taku"`) {
		t.Fatalf("unexpected remove output: %s", rmOut)
	}

	err = runCLIExpectingError(t, opts, "deals", "watch", "remove", "taku")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error on duplicate remove, got %v", err)
	}
}

func TestCLIDealsWatchImportCSVFixtures(t *testing.T) {
	dir := t.TempDir()
	csv29034 := filepath.Join(dir, "29034_appsumo_monitor_24_06_13.csv")
	csv82725 := filepath.Join(dir, "82725_urls.csv")

	body29034 := "\xef\xbb\xbfLinks,Tittle,Note,To go,Result,Result-yes,Notified\n" +
		"https://appsumo.com/products/adscook/,Ads cook,,y,Not found,,\n" +
		"https://appsumo.com/products/mini-course-generator/,Minicourse,,y,Not found,,\n" +
		"https://appsumo.com/products/adsbot/,Adsbot,,y,Not found,,\n" +
		"https://appsumo.com/products/adyouneed/#reviews,ADYOUNEED,,y,Not found,,\n" +
		"https://appsumo.com/products/nytroseo/,Nytro SEO,,y,Not found,,\n" +
		"https://appsumo.com/products/adriel/#pricePlans,Ad Riel,,y,Not found,,\n" +
		"https://appsumo.com/products/answerly/,Answer,,y,Not found,,\n" +
		"https://appsumo.com/products/chargekeep/,Chargekeep,payment recurring,y,Not found,,\n" +
		"https://appsumo.com/products/quickads/,ads writer,not so good,y,Not found,,\n" +
		"https://appsumo.com/products/xinterview/,X-Interview,Hiring,a,,Found,\n" +
		"https://appsumo.com/products/btrendy/,Btrendy,KoL,a,Not found,,\n" +
		"\"https://appsumo.com/products/influencersoft/\n\",\"InfluencerSoft\n\",Visualized funnel,y,Not found,,\n" +
		"https://appsumo.com/products/north-commerce/#overview,North Commerce,$199/25,a,Not found,,\n" +
		"https://appsumo.com/products/wondr-ai/,Wondr AI,定制化 - 自动化,a,Not found,,\n" +
		"https://appsumo.com/products/gozen-growth/,GoZen Growth,Email,y,Not found,,\n" +
		"https://appsumo.com/products/zylvie/,Zylvie,Digital product sales - ⭐️,a,,Found,\n" +
		"https://appsumo.com/products/flipbooklets/#pricePlans,,Flip Book - B2B PDF,a,Not found,,\n" +
		"https://appsumo.com/products/taku/,Taku,pop,a,Not found,,\n" +
		"https://appsumo.com/products/productscope-ai/,,,,,,\n" +
		",,,,,,\n"

	body82725 := "product_name,url,notify_when_in_stock,last_status_code,in_stock,message_date,message,message_sent_at\n" +
		",https://appsumo.com/products/boostspace/,,200,false,,,\n" +
		",https://appsumo.com/products/acumbamail/,,200,true,,,\n"

	if err := os.WriteFile(csv29034, []byte(body29034), 0o600); err != nil {
		t.Fatalf("write 29034 fixture: %v", err)
	}
	if err := os.WriteFile(csv82725, []byte(body82725), 0o600); err != nil {
		t.Fatalf("write 82725 fixture: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "appsumo.db")
	opts := cli.Options{DBPath: dbPath}

	addOut := runCLI(t, opts, "deals", "watch", "add", "--import-csv", csv29034, "--import-csv", csv82725, "--json")
	var addResp struct {
		Added int `json:"added"`
	}
	if err := json.Unmarshal([]byte(addOut), &addResp); err != nil {
		t.Fatalf("unmarshal import response: %v\n%s", err, addOut)
	}
	if addResp.Added != 21 {
		t.Fatalf("expected 21 imported unique deals, got %d\n%s", addResp.Added, addOut)
	}

	listOut := runCLI(t, opts, "deals", "watch", "list", "--json")
	var listResp struct {
		Count int `json:"count"`
		Deals []struct {
			Slug              string `json:"slug"`
			URL               string `json:"url"`
			Title             string `json:"title"`
			Note              string `json:"note"`
			NotifyWhenInStock bool   `json:"notify_when_in_stock"`
		} `json:"deals"`
	}
	if err := json.Unmarshal([]byte(listOut), &listResp); err != nil {
		t.Fatalf("unmarshal list response: %v\n%s", err, listOut)
	}
	if listResp.Count != 21 || len(listResp.Deals) != 21 {
		t.Fatalf("expected 21 listed deals, got count=%d len=%d", listResp.Count, len(listResp.Deals))
	}

	bySlug := map[string]struct {
		URL    string
		Title  string
		Note   string
		Notify bool
	}{}
	for _, d := range listResp.Deals {
		bySlug[d.Slug] = struct {
			URL    string
			Title  string
			Note   string
			Notify bool
		}{URL: d.URL, Title: d.Title, Note: d.Note, Notify: d.NotifyWhenInStock}
	}

	inf := bySlug["influencersoft"]
	if inf.URL != "https://appsumo.com/products/influencersoft/" || inf.Title != "InfluencerSoft" || !inf.Notify {
		t.Fatalf("multiline influencersoft normalization failed: %+v", inf)
	}
	flip := bySlug["flipbooklets"]
	if flip.Note != "Flip Book - B2B PDF" || !flip.Notify {
		t.Fatalf("flipbooklets note/notify mismatch: %+v", flip)
	}
	scope := bySlug["productscope-ai"]
	if scope.Notify {
		t.Fatalf("productscope-ai empty To go should default notify false: %+v", scope)
	}
	if _, ok := bySlug["boostspace"]; !ok {
		t.Fatalf("missing boostspace from 82725 CSV")
	}
	if _, ok := bySlug["acumbamail"]; !ok {
		t.Fatalf("missing acumbamail from 82725 CSV")
	}
}

func TestCLIDealsWatchRunNeverSendsCookieAndTracksTransitions(t *testing.T) {
	phase := 1
	failZylvie := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Errorf("public watch run carried a session cookie on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/products/acumbamail/":
			status := "Ended"
			price := "119.00"
			if phase == 2 {
				status = "Public"
				price = "99.00"
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><script id="__NEXT_DATA__" type="application/json">{
  "props": {"pageProps": {"deal": {
    "id": 268496, "slug": "acumbamail", "public_name": "Acumbamail", "deal_status": "` + status + `",
    "plans": [{"id": 1, "tier": 1, "price": "` + price + `", "original_price": "500.00", "is_active": true}],
    "founders": {"posts": [{"id": 10}]},
    "deal_review": {"review_count": 240, "average_rating": "4.65"}
  }}}
}</script></html>`))
		case "/products/boostspace/":
			if phase == 2 {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><script id="__NEXT_DATA__" type="application/json">{
  "props": {"pageProps": {"deal": {
    "id": 235474, "slug": "boostspace", "public_name": "Boost.space", "deal_status": "Public",
    "plans": [{"id": 1, "tier": 1, "price": "79.00", "original_price": "499.00", "is_active": true}],
    "deal_review": {"review_count": 88, "average_rating": "4.90"}
  }}}
}</script></html>`))
		case "/products/zylvie/":
			if failZylvie {
				http.Error(w, "upstream error", http.StatusInternalServerError)
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dbPath := filepath.Join(t.TempDir(), "appsumo.db")
	opts := cli.Options{
		BaseURL:    server.URL,
		Cookie:     "secret-buyer-cookie",
		HTTPClient: server.Client(),
		DBPath:     dbPath,
	}

	_ = runCLI(t, opts, "deals", "watch", "add", "acumbamail", "boostspace", "zylvie", "--notify")

	// Phase 1: initial baseline (acumbamail Ended, boostspace Public, zylvie 404 not_found).
	run1Out := runCLI(t, opts, "deals", "watch", "run", "--json")
	var rep1 struct {
		Checked   int `json:"checked"`
		Available int `json:"available"`
		Errors    int `json:"errors"`
		Changes   []struct {
			Slug string `json:"slug"`
			Kind string `json:"kind"`
		} `json:"changes"`
		Results []struct {
			Slug       string   `json:"slug"`
			HTTPStatus int      `json:"http_status"`
			DealStatus string   `json:"deal_status"`
			InStock    bool     `json:"in_stock"`
			Price      *float64 `json:"price"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(run1Out), &rep1); err != nil {
		t.Fatalf("unmarshal phase 1 json: %v\n%s", err, run1Out)
	}
	if rep1.Checked != 3 || rep1.Available != 1 || rep1.Errors != 0 || len(rep1.Changes) != 3 {
		t.Fatalf("unexpected phase 1 summary: %+v", rep1)
	}
	if rep1.Results[2].Slug != "zylvie" || rep1.Results[2].DealStatus != "not_found" || rep1.Results[2].HTTPStatus != 404 {
		t.Fatalf("expected zylvie 404 not_found, got %+v", rep1.Results[2])
	}

	// Verify deals watch list surfaces the recorded snapshot.
	listOut := runCLI(t, opts, "deals", "watch", "list", "--json")
	if !strings.Contains(listOut, `"deal_status": "Public"`) || !strings.Contains(listOut, `"deal_status": "not_found"`) {
		t.Fatalf("watch list missing latest snapshot fields:\n%s", listOut)
	}

	// Phase 2: acumbamail comes back Public at $99, boostspace disappears (404).
	phase = 2
	run2Out := runCLI(t, opts, "deals", "watch", "run", "--json")
	var rep2 struct {
		Available int `json:"available"`
		Changes   []struct {
			Slug   string `json:"slug"`
			Kind   string `json:"kind"`
			Before string `json:"before"`
			After  string `json:"after"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(run2Out), &rep2); err != nil {
		t.Fatalf("unmarshal phase 2 json: %v\n%s", err, run2Out)
	}
	if rep2.Available != 1 {
		t.Fatalf("expected 1 available in phase 2, got %d", rep2.Available)
	}

	hasChange := func(slug, kind string) bool {
		for _, ch := range rep2.Changes {
			if ch.Slug == slug && ch.Kind == kind {
				return true
			}
		}
		return false
	}
	if !hasChange("acumbamail", "became_available") || !hasChange("acumbamail", "price_changed") || !hasChange("acumbamail", "status_changed") {
		t.Fatalf("missing expected acumbamail transitions: %+v", rep2.Changes)
	}
	if !hasChange("boostspace", "became_unavailable") || !hasChange("boostspace", "not_found") || hasChange("boostspace", "price_changed") {
		t.Fatalf("unexpected boostspace transitions on 404: %+v", rep2.Changes)
	}

	// --limit 1 stops after first alphabetical slug.
	limitOut := runCLI(t, opts, "deals", "watch", "run", "--limit", "1", "--json")
	var repLimit struct {
		Checked int `json:"checked"`
		Results []struct {
			Slug string `json:"slug"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(limitOut), &repLimit); err != nil {
		t.Fatalf("unmarshal limit json: %v\n%s", err, limitOut)
	}
	if repLimit.Checked != 1 || len(repLimit.Results) != 1 || repLimit.Results[0].Slug != "acumbamail" {
		t.Fatalf("unexpected --limit 1 result: %+v", repLimit)
	}

	// Phase 3: HTTP 500 error returns non-nil error while persisting healthy siblings.
	failZylvie = true
	err := runCLIExpectingError(t, opts, "deals", "watch", "run")
	if err == nil || !strings.Contains(err.Error(), "1 watched deal check(s) failed") {
		t.Fatalf("expected watch run failure summary, got %v", err)
	}
}

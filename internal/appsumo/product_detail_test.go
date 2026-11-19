package appsumo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanProductSlug(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"poppy-ai", "poppy-ai"},
		{"/poppy-ai/", "poppy-ai"},
		{"https://appsumo.com/products/poppy-ai/", "poppy-ai"},
		{"https://appsumo.com/products/poppy-ai", "poppy-ai"},
		{"https://appsumo.com/products/poppy-ai/reviews/", "poppy-ai"},
		{"http://appsumo.com/products/test-tool/?ref=123", "test-tool"},
		{"appsumo.com/products/flipbooklets/?query=test#pricing", "flipbooklets"},
		{"products/flipbooklets?utm_source=email", "flipbooklets"},
		{"flipbooklets/?foo=bar#section", "flipbooklets"},
		{"flipbooklets#overview", "flipbooklets"},
	}

	for _, tc := range tests {
		got := CleanProductSlug(tc.input)
		if got != tc.expected {
			t.Errorf("CleanProductSlug(%q) = %q, want %q", tc.input, got, tc.expected)
		}
	}
}

func TestFetchProductDeal(t *testing.T) {
	sampleHTML := `<!DOCTYPE html><html><head>
<script id="__NEXT_DATA__" type="application/json">
{
  "props": {
    "pageProps": {
      "deal": {
        "id": 255707,
        "slug": "poppy-ai",
        "public_name": "Poppy AI",
        "product_url": "https://getpoppy.ai/",
        "deal_status": "Ended",
        "refundable_days": 60,
        "plans": [
          {
            "id": 287128,
            "tier": 1,
            "plan_type": "Lifetime Deal",
            "price": "279.00",
            "original_price": "649.00",
            "is_active": true,
            "plan_features": [{"feature": "<b>500</b> Monthly credits"}]
          }
        ],
        "default_plan_terms": [{"id": 1, "text": "Lifetime access"}],
        "common_features": [{"id": 2, "text": "MCPs"}],
        "faqs": [{"id": 3, "question": "What is Poppy?", "answer": "An AI workspace"}],
        "founders": {
          "data": {
            "company_size": "11-50",
            "headquarters": "San Francisco, US",
            "founded_at": "2024-05-11",
            "product_stage": {"label": "Expansion", "value": "expansion", "description": ""},
            "financial_stage": {"label": "Bootstrapped", "value": "bootstrapped", "description": ""},
            "is_verified": true
          },
          "links": [{"id": 4, "type": "twitter", "title": "Twitter", "url": "https://x.com/poppy"}],
          "posts": [{"id": 5, "title": "Hello", "message": "<p>Welcome!</p>", "created": "2024-05-12", "user": {"username": "qazi", "first_name": "Rafeh", "last_name": "Qazi", "avatar": "", "linkedin_url": ""}}]
        },
        "deal_review": {
          "review_count": 161,
          "average_rating": "4.83",
          "review_count_5_tacos": 153,
          "review_count_1_tacos": 5
        }
      }
    }
  }
}
</script>
</head><body></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(sampleHTML))
	}))
	defer server.Close()

	client := NewClient(ClientOptions{
		BaseURL:    server.URL,
		HTTPClient: server.Client(),
	})

	deal, err := client.FetchProductDeal(context.Background(), "poppy-ai")
	if err != nil {
		t.Fatalf("FetchProductDeal failed: %v", err)
	}

	if deal.PublicName != "Poppy AI" {
		t.Errorf("PublicName = %q, want 'Poppy AI'", deal.PublicName)
	}
	if deal.Slug != "poppy-ai" {
		t.Errorf("Slug = %q, want 'poppy-ai'", deal.Slug)
	}
	if len(deal.Plans) != 1 {
		t.Errorf("Plans count = %d, want 1", len(deal.Plans))
	}
	if len(deal.FAQs) != 1 {
		t.Errorf("FAQs count = %d, want 1", len(deal.FAQs))
	}
	if len(deal.Founders.Posts) != 1 {
		t.Errorf("Founders posts count = %d, want 1", len(deal.Founders.Posts))
	}
	if deal.Ratings == nil || *deal.Ratings.ReviewCount != 161 {
		t.Errorf("Ratings count = %v, want 161", deal.Ratings)
	}

	// Test SaveToDirectory & GenerateMarkdownDossier
	archive := &FullProductArchive{
		ScrapedAt: "2026-10-07T02:00:00Z",
		Slug:      deal.Slug,
		Deal:      *deal,
		Reviews: []Review{
			{
				ID:      101,
				Title:   "Great tool",
				Comment: "Really helps with creative workflows",
				Rating:  intPtr(5),
				User:    ReviewUser{Username: "happyuser"},
			},
		},
		Questions: []Question{
			{
				ID:      201,
				Title:   "Does it support BYOK?",
				Comment: "Can I bring my own API key?",
				User:    QuestionUser{Username: "asker"},
			},
		},
	}

	tempDir, err := os.MkdirTemp("", "appsumo_scrape_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	if err := archive.SaveToDirectory(tempDir); err != nil {
		t.Fatalf("SaveToDirectory failed: %v", err)
	}

	for _, name := range []string{"deal.json", "reviews.json", "questions.json", "faqs.json", "founders.json", "full_archive.json", "DOSSIER.md"} {
		path := filepath.Join(tempDir, name)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected file %s to exist, got err: %v", name, err)
		}
	}
}

func TestFetchProductDealWithStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/products/acumbamail/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!DOCTYPE html><html><script id="__NEXT_DATA__" type="application/json">{
  "props": {"pageProps": {"deal": {
    "id": 268496, "slug": "acumbamail", "public_name": "Acumbamail", "deal_status": "Public",
    "plans": [
      {"id": 1, "tier": 2, "price": "219.00", "original_price": "999.00", "is_active": true},
      {"id": 2, "tier": 1, "price": "119.00", "original_price": "500.00", "is_active": true}
    ],
    "founders": {"posts": [{"id": 10}, {"id": 11}]},
    "deal_review": {"review_count": 240, "average_rating": "4.65"}
  }}}
}</script></html>`))
		case "/products/boostspace/":
			w.Header().Set("Content-Type", "text/html")
			// Mirrors real AppSumo ended pages: plans[].is_active remains true while deal_status is "Ended".
			w.Write([]byte(`<!DOCTYPE html><html><script id="__NEXT_DATA__" type="application/json">{
  "props": {"pageProps": {"deal": {
    "id": 235474, "slug": "boostspace", "public_name": "Boost.space", "deal_status": "Ended",
    "plans": [{"id": 1, "tier": 1, "price": "79.00", "original_price": "499.00", "is_active": true}],
    "founders": {"posts": [{"id": 9}]},
    "deal_review": {"review_count": 88, "average_rating": "4.90"}
  }}}
}</script></html>`))
		case "/products/inactive-plans/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!DOCTYPE html><html><script id="__NEXT_DATA__" type="application/json">{
  "props": {"pageProps": {"deal": {
    "id": 999, "slug": "inactive-plans", "public_name": "Inactive Plans", "deal_status": "Public",
    "plans": [{"id": 1, "tier": 1, "price": "49.00", "original_price": "199.00", "is_active": false}]
  }}}
}</script></html>`))
		case "/products/removed-410/":
			http.Error(w, "gone", http.StatusGone)
		case "/products/server-err/":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(ClientOptions{
		BaseURL:    server.URL,
		HTTPClient: server.Client(),
	})
	ctx := context.Background()

	live, err := client.FetchProductDealWithStatus(ctx, "https://appsumo.com/products/acumbamail/#overview")
	if err != nil {
		t.Fatalf("live check error: %v", err)
	}
	if !live.InStock || live.DealStatus != "Public" || live.HTTPStatus != 200 {
		t.Fatalf("unexpected live status: %#v", live)
	}
	if live.Price == nil || *live.Price != 119.0 || live.OriginalPrice == nil || *live.OriginalPrice != 500.0 {
		t.Fatalf("unexpected live pricing: %#v", live)
	}
	if live.ReviewCount == nil || *live.ReviewCount != 240 || live.AverageRating == nil || *live.AverageRating != 4.65 || live.FounderPostsCount != 2 {
		t.Fatalf("unexpected live metrics: %#v", live)
	}

	ended, err := client.FetchProductDealWithStatus(ctx, "boostspace")
	if err != nil {
		t.Fatalf("ended check error: %v", err)
	}
	if ended.InStock || ended.DealStatus != "Ended" || ended.Price == nil || *ended.Price != 79.0 {
		t.Fatalf("ended deal must stay out of stock even if plans[].is_active is true: %#v", ended)
	}

	inactive, err := client.FetchProductDealWithStatus(ctx, "inactive-plans")
	if err != nil {
		t.Fatalf("inactive plans check error: %v", err)
	}
	if inactive.InStock {
		t.Fatalf("deal with all plans is_active=false must be out of stock: %#v", inactive)
	}

	missing, err := client.FetchProductDealWithStatus(ctx, "does-not-exist")
	if err != nil {
		t.Fatalf("404 check error: %v", err)
	}
	if missing.InStock || missing.DealStatus != "not_found" || missing.HTTPStatus != 404 {
		t.Fatalf("unexpected 404 result: %#v", missing)
	}

	gone, err := client.FetchProductDealWithStatus(ctx, "removed-410")
	if err != nil {
		t.Fatalf("410 check error: %v", err)
	}
	if gone.InStock || gone.DealStatus != "not_found" || gone.HTTPStatus != 410 {
		t.Fatalf("unexpected 410 result: %#v", gone)
	}

	if _, err := client.FetchProductDealWithStatus(ctx, "server-err"); err == nil {
		t.Fatalf("expected error on HTTP 500")
	}
}

func intPtr(i int) *int {
	return &i
}

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	"github.com/vecyang1/appsumo-cli/internal/store"
)

func TestWatchedDealsCRUDAndPreserveNonEmptyFields(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	if err := db.UpsertWatchedDeals(ctx, []store.WatchedDeal{
		{
			Slug:              "flipbooklets",
			URL:               "https://appsumo.com/products/flipbooklets/",
			Title:             "FlipBooklets",
			Note:              "B2B PDF",
			NotifyWhenInStock: true,
			Source:            "29034.csv",
		},
		{
			Slug:              "acumbamail",
			URL:               "https://appsumo.com/products/acumbamail/",
			NotifyWhenInStock: false,
			Source:            "82725.csv",
		},
	}); err != nil {
		t.Fatalf("UpsertWatchedDeals initial: %v", err)
	}

	// Re-upserting with empty title/note must preserve existing metadata while allowing notify toggle.
	if err := db.UpsertWatchedDeals(ctx, []store.WatchedDeal{
		{
			Slug:              "https://appsumo.com/products/flipbooklets/#pricePlans",
			NotifyWhenInStock: true,
		},
	}); err != nil {
		t.Fatalf("UpsertWatchedDeals update: %v", err)
	}

	listed, err := db.ListWatchedDeals(ctx)
	if err != nil {
		t.Fatalf("ListWatchedDeals: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("got %d watched deals, want 2", len(listed))
	}
	if listed[0].Slug != "acumbamail" || listed[1].Slug != "flipbooklets" {
		t.Fatalf("unexpected slug sort order: %#v", listed)
	}
	if listed[1].Title != "FlipBooklets" || listed[1].Note != "B2B PDF" || !listed[1].NotifyWhenInStock {
		t.Fatalf("metadata preservation failed: %#v", listed[1])
	}

	removed, err := db.RemoveWatchedDeal(ctx, "https://appsumo.com/products/acumbamail/#overview")
	if err != nil {
		t.Fatalf("RemoveWatchedDeal: %v", err)
	}
	if !removed {
		t.Fatal("expected RemoveWatchedDeal to report true")
	}
	removedAgain, err := db.RemoveWatchedDeal(ctx, "acumbamail")
	if err != nil {
		t.Fatalf("RemoveWatchedDeal second call: %v", err)
	}
	if removedAgain {
		t.Fatal("expected second RemoveWatchedDeal to report false")
	}

	afterRemove, err := db.ListWatchedDeals(ctx)
	if err != nil {
		t.Fatalf("ListWatchedDeals after remove: %v", err)
	}
	if len(afterRemove) != 1 || afterRemove[0].Slug != "flipbooklets" {
		t.Fatalf("unexpected list after remove: %#v", afterRemove)
	}
}

func TestWatchedDealSnapshotsNullableRoundTripAndTransitions(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	if err := db.UpsertWatchedDeals(ctx, []store.WatchedDeal{
		{Slug: "boostspace", URL: "https://appsumo.com/products/boostspace/", NotifyWhenInStock: true},
	}); err != nil {
		t.Fatalf("UpsertWatchedDeals: %v", err)
	}

	t0 := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	snap0, err := db.RecordWatchedDealSnapshot(ctx, t0, &appsumo.WatchedDealCheck{
		Slug:       "boostspace",
		HTTPStatus: 200,
		DealStatus: "Ended",
		InStock:    false,
		// Leave Price/OriginalPrice/ReviewCount/AverageRating nil to verify NULL round-trip.
	})
	if err != nil {
		t.Fatalf("RecordWatchedDealSnapshot t0: %v", err)
	}

	initialChanges := store.DetectWatchedDealChanges(nil, snap0)
	if len(initialChanges) != 1 || initialChanges[0].Kind != "initial" {
		t.Fatalf("unexpected initial changes: %#v", initialChanges)
	}

	latest0, err := db.LatestWatchedDealSnapshot(ctx, "boostspace")
	if err != nil {
		t.Fatalf("LatestWatchedDealSnapshot t0: %v", err)
	}
	if latest0 == nil || latest0.Price != nil || latest0.ReviewCount != nil || latest0.AverageRating != nil {
		t.Fatalf("nil snapshot fields were coerced to non-nil: %#v", latest0)
	}

	// Second check 5ms later comes back in stock with explicit pricing.
	t1 := t0.Add(5 * time.Millisecond)
	snap1, err := db.RecordWatchedDealSnapshot(ctx, t1, &appsumo.WatchedDealCheck{
		Slug:              "boostspace",
		HTTPStatus:        200,
		DealStatus:        "Public",
		InStock:           true,
		Price:             floatPtr(79),
		OriginalPrice:     floatPtr(499),
		ActivePlanCount:   3,
		ReviewCount:       intPtr(120),
		AverageRating:     floatPtr(4.92),
		FounderPostsCount: 2,
	})
	if err != nil {
		t.Fatalf("RecordWatchedDealSnapshot t1: %v", err)
	}

	changes1 := store.DetectWatchedDealChanges(latest0, snap1)
	kinds1 := map[string]bool{}
	for _, ch := range changes1 {
		kinds1[ch.Kind] = true
	}
	if !kinds1["became_available"] || !kinds1["status_changed"] || !kinds1["price_changed"] {
		t.Fatalf("expected became_available, status_changed, price_changed, got %#v", changes1)
	}

	// Verify ListWatchedDeals picks sub-second newest snapshot.
	listed, err := db.ListWatchedDeals(ctx)
	if err != nil {
		t.Fatalf("ListWatchedDeals: %v", err)
	}
	if len(listed) != 1 || listed[0].Latest == nil || !listed[0].Latest.InStock || listed[0].Latest.Price == nil || *listed[0].Latest.Price != 79 {
		t.Fatalf("ListWatchedDeals did not return latest sub-second snapshot: %#v", listed)
	}

	// Price drops while remaining Public.
	t2 := t1.Add(5 * time.Millisecond)
	snap2, err := db.RecordWatchedDealSnapshot(ctx, t2, &appsumo.WatchedDealCheck{
		Slug:            "boostspace",
		HTTPStatus:      200,
		DealStatus:      "Public",
		InStock:         true,
		Price:           floatPtr(59),
		ActivePlanCount: 3,
	})
	if err != nil {
		t.Fatalf("RecordWatchedDealSnapshot t2: %v", err)
	}
	changes2 := store.DetectWatchedDealChanges(snap1, snap2)
	if len(changes2) != 1 || changes2[0].Kind != "price_changed" || changes2[0].Before != "79.00" || changes2[0].After != "59.00" {
		t.Fatalf("expected single price_changed 79.00->59.00, got %#v", changes2)
	}

	// Page becomes 404 not_found.
	t3 := t2.Add(5 * time.Millisecond)
	snap3, err := db.RecordWatchedDealSnapshot(ctx, t3, &appsumo.WatchedDealCheck{
		Slug:       "boostspace",
		HTTPStatus: 404,
		DealStatus: "not_found",
		InStock:    false,
	})
	if err != nil {
		t.Fatalf("RecordWatchedDealSnapshot t3: %v", err)
	}
	changes3 := store.DetectWatchedDealChanges(snap2, snap3)
	kinds3 := map[string]bool{}
	for _, ch := range changes3 {
		kinds3[ch.Kind] = true
	}
	if !kinds3["became_unavailable"] || !kinds3["not_found"] || kinds3["price_changed"] {
		t.Fatalf("unexpected changes on 404 transition: %#v", changes3)
	}
}

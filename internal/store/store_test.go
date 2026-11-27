package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	"github.com/vecyang1/appsumo-cli/internal/store"
)

func TestStoreUpsertSearchAndReadOnlySQL(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	products := []appsumo.Product{
		{ID: 1, UUID: "u1", InvoiceUUID: "i1", Name: "Letterly", Slug: "letterly", Status: "activated", PlanName: "Tier 1", SupportEmail: "fixture-support-contact"},
		{ID: 2, UUID: "u2", InvoiceUUID: "i2", Name: "Buildfast", Slug: "buildfast", Status: "expired", PlanName: "Tier 2"},
	}
	if err := db.UpsertProducts(ctx, products); err != nil {
		t.Fatalf("UpsertProducts returned error: %v", err)
	}

	found, err := db.SearchProducts(ctx, "letter")
	if err != nil {
		t.Fatalf("SearchProducts returned error: %v", err)
	}
	if len(found) != 1 || found[0].Name != "Letterly" {
		t.Fatalf("unexpected search results: %#v", found)
	}

	rows, err := db.QueryReadOnly(ctx, "select name, status from products where status = 'expired'")
	if err != nil {
		t.Fatalf("QueryReadOnly returned error: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "Buildfast" || rows[0]["status"] != "expired" {
		t.Fatalf("unexpected SQL rows: %#v", rows)
	}

	if err := db.UpsertProducts(ctx, []appsumo.Product{
		{ID: 3, UUID: "u3", InvoiceUUID: "i3", Name: "Fresh", Slug: "fresh", Status: "active", PlanName: "Tier 3"},
	}); err != nil {
		t.Fatalf("UpsertProducts after read-only query returned error: %v", err)
	}
}

func TestQueryReadOnlyRejectsWrites(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	if _, err := db.QueryReadOnly(ctx, "delete from products"); err == nil {
		t.Fatalf("expected write query rejection")
	}
}

// A multi-line SELECT is the normal shape for anything worth querying. The guard
// used to test for the literal "select " and rejected a query whose first
// whitespace was a newline.
func TestQueryReadOnlyAcceptsMultiLineSelect(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	query := "select\n  status,\n  count(*) as n\nfrom products\ngroup by status"
	if _, err := db.QueryReadOnly(ctx, query); err != nil {
		t.Fatalf("multi-line select was rejected: %v", err)
	}

	// Widening the first-token check must not let a write through on a newline.
	if _, err := db.QueryReadOnly(ctx, "delete\n  from products"); err == nil {
		t.Fatal("multi-line delete was accepted")
	}
}

func TestStoreSaveProductSyncRefundMetadataAndLegacyFallback(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	defer db.Close()

	// Unsynced empty DB returns nil metadata.
	meta, err := db.ProductsSyncMeta(ctx)
	if err != nil {
		t.Fatalf("ProductsSyncMeta on empty DB: %v", err)
	}
	if meta != nil {
		t.Fatalf("expected nil sync meta on empty DB, got %#v", meta)
	}

	// Simulate legacy DB: UpsertProducts without sync_meta row.
	if err := db.UpsertProducts(ctx, []appsumo.Product{
		{ID: 1, UUID: "u-poppy", Name: "SampleTool", Slug: "sample-tool", Status: "activated", PlanName: "Tier 1"},
	}); err != nil {
		t.Fatalf("UpsertProducts: %v", err)
	}
	legacyMeta, err := db.ProductsSyncMeta(ctx)
	if err != nil {
		t.Fatalf("ProductsSyncMeta legacy fallback: %v", err)
	}
	if legacyMeta == nil || !legacyMeta.Inferred || legacyMeta.IncludesRefunded {
		t.Fatalf("expected inferred legacy meta with includes_refunded=false, got %#v", legacyMeta)
	}

	// Full sync transitions previously activated product to refunded and stores sync_meta.
	syncedAt := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)
	if err := db.SaveProductSync(ctx, []appsumo.Product{
		{
			ID: 1, UUID: "u-poppy", Name: "SampleTool", Slug: "sample-tool", Status: "refunded",
			PlanName: "License Tier 1", PurchaseDate: "2026-08-17T02:37:51Z",
			IsRefunded: true, DateRefunded: "2026-10-15T07:17:30-05:00",
		},
		{
			ID: 2, UUID: "u-active", Name: "KeepTool", Slug: "keep-tool", Status: "activated",
			PlanName: "Tier 1", PurchaseDate: "2026-09-01T00:00:00Z",
		},
	}, store.SyncMeta{
		LastSyncedAt:     syncedAt,
		SyncedCount:      2,
		DeclaredTotal:    2,
		Filters:          "active,outdated,refunded",
		IncludesRefunded: true,
	}); err != nil {
		t.Fatalf("SaveProductSync: %v", err)
	}

	gotMeta, err := db.ProductsSyncMeta(ctx)
	if err != nil {
		t.Fatalf("ProductsSyncMeta after sync: %v", err)
	}
	if gotMeta == nil || gotMeta.Inferred || !gotMeta.IncludesRefunded || !gotMeta.LastSyncedAt.Equal(syncedAt) {
		t.Fatalf("unexpected sync meta: %#v", gotMeta)
	}

	// Search must surface refunded products and preserve date_refunded.
	found, err := db.SearchProducts(ctx, "sample")
	if err != nil {
		t.Fatalf("SearchProducts: %v", err)
	}
	if len(found) != 1 || found[0].Status != "refunded" || found[0].RefundDate() != "2026-10-15T07:17:30-05:00" {
		t.Fatalf("refunded product not surfaced cleanly: %#v", found)
	}

	// SQL columns is_refunded and date_refunded are directly queryable.
	rows, err := db.QueryReadOnly(ctx, "select name, status, is_refunded, date_refunded from products where is_refunded = 1")
	if err != nil {
		t.Fatalf("QueryReadOnly refund columns: %v", err)
	}
	if len(rows) != 1 || rows[0]["status"] != "refunded" || rows[0]["date_refunded"] != "2026-10-15T07:17:30-05:00" {
		t.Fatalf("unexpected SQL refund row: %#v", rows)
	}

	refundedOnly, err := db.SearchProductsFiltered(ctx, "", "refunded")
	if err != nil {
		t.Fatalf("SearchProductsFiltered: %v", err)
	}
	if len(refundedOnly) != 1 || refundedOnly[0].UUID != "u-poppy" {
		t.Fatalf("status filter failed: %#v", refundedOnly)
	}
}

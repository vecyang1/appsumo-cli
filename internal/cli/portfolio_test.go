package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	"github.com/vecyang1/appsumo-cli/internal/cli"
	"github.com/vecyang1/appsumo-cli/internal/store"
)

// TestCLIPortfolioDoesNotBelieveTheRedemptionFlag is the end-to-end version of
// the account defect: the fixture reports is_redeemed false on every product,
// exactly as the live API does, including on products the buyer has redeemed.
// A rollup that trusted the flag would print an action list of every product.
func TestCLIPortfolioDoesNotBelieveTheRedemptionFlag(t *testing.T) {
	server := newFixtureServer(t)
	defer server.Close()
	dbPath := filepath.Join(t.TempDir(), "appsumo.db")

	options := cli.Options{
		BaseURL:    server.URL,
		Cookie:     "fixture-cookie-header",
		HTTPClient: server.Client(),
		DBPath:     dbPath,
	}
	runCLI(t, options, "sync")

	out, errOut := runCLICapturingStderr(t, options, "portfolio", "--json")

	var report struct {
		Source  string `json:"source"`
		Summary struct {
			Products           int            `json:"products"`
			ByRedemption       map[string]int `json:"by_redemption"`
			AwaitingRedemption []struct {
				Slug string `json:"slug"`
			} `json:"awaiting_redemption"`
			Warnings []string `json:"warnings"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("portfolio --json is not valid JSON: %v\n%s", err, out)
	}
	if report.Source != "local" {
		t.Fatalf("portfolio read %q, want the local database by default", report.Source)
	}
	if report.Summary.Products == 0 {
		t.Fatal("portfolio summarised no products after a sync")
	}
	// The fixture products carry a redeem_date, so none of them are awaiting
	// redemption even though every is_redeemed is false.
	if len(report.Summary.AwaitingRedemption) != 0 {
		t.Fatalf("the flag was believed; action list should be empty: %#v", report.Summary.AwaitingRedemption)
	}
	if report.Summary.ByRedemption["redeemed"] != report.Summary.Products {
		t.Fatalf("redemption derived wrong: %#v", report.Summary.ByRedemption)
	}
	if len(report.Summary.Warnings) == 0 {
		t.Fatal("JSON consumers got no warning that the flag disagrees with the dates")
	}
	if !strings.Contains(errOut, "is_redeemed is false on") {
		t.Fatalf("the flag disagreement was not announced on stderr: %q", errOut)
	}
}

// An empty database must say what to do, not print a confident set of zeroes.
func TestCLIPortfolioOnAnEmptyDatabaseGivesARemedy(t *testing.T) {
	options := cli.Options{DBPath: filepath.Join(t.TempDir(), "appsumo.db")}
	out, errOut := runCLICapturingStderr(t, options, "portfolio")

	if !strings.Contains(errOut, "appsumo sync") {
		t.Fatalf("no remedy for an empty database: %q", errOut)
	}
	if !strings.Contains(out, "0 products") {
		t.Fatalf("unexpected output for an empty database: %q", out)
	}
}

func TestCLIFullLifecycleSyncRefundVisibilityAndStalenessGate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "fixture-cookie-header" {
			http.Error(w, "missing cookie", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/v2/account/products/" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("f") {
		case "active":
			writeJSON(t, w, productsEnvelope(1, nil, nil, []map[string]any{{
				"id": 1, "uuid": "u-act", "invoice_uuid": "i1", "name": "Letterly", "slug": "letterly",
				"status": "activated", "plan_name": "Tier 1", "purchase_date": "2026-01-10T00:00:00Z",
				"redeem_date": "2026-01-11T00:00:00Z", "is_redeemed": true, "is_refunded": false,
				"has_active_license": true, "can_transfer_license": true, "is_refundable": false,
			}}))
		case "outdated":
			writeJSON(t, w, productsEnvelope(1, nil, nil, []map[string]any{{
				"id": 2, "uuid": "u-out", "invoice_uuid": "i2", "name": "OldTool", "slug": "old-tool",
				"status": "outdated", "plan_name": "Tier 1", "purchase_date": "2024-06-13T00:00:00Z",
				"redeem_date": "2024-08-12T00:00:00Z", "is_redeemed": true, "is_refunded": false,
				"has_active_license": false, "can_transfer_license": false, "is_refundable": false,
			}}))
		case "refunded":
			writeJSON(t, w, productsEnvelope(1, nil, nil, []map[string]any{{
				"id": 3, "uuid": "u-ref", "invoice_uuid": "i3", "name": "Poppy AI", "slug": "poppy-ai",
				"status": "refunded", "plan_name": "License Tier 1",
				"purchase_date": "2026-08-17T02:37:51Z", "redeem_date": "2026-10-16T02:37:51Z",
				"is_redeemed": 0, "is_refunded": true, "date_refunded": "2026-10-15T07:17:30-05:00",
				"has_active_license": false, "can_transfer_license": false, "is_refundable": false,
			}}))
		default:
			t.Fatalf("unexpected filter %q", r.URL.Query().Get("f"))
		}
	}))
	defer server.Close()

	dbPath := filepath.Join(t.TempDir(), "appsumo.db")
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)

	// 1. Unsynced empty DB must warn on search and report unverified_unsynced.
	unsyncedOut, unsyncedErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return now },
	}, "search", "poppy", "--json")
	var unsyncedReport struct {
		AbsenceStatus string   `json:"absence_status"`
		Warnings      []string `json:"warnings"`
		Cache         struct {
			Synced bool `json:"synced"`
			Stale  bool `json:"stale"`
		} `json:"cache"`
	}
	if err := json.Unmarshal([]byte(unsyncedOut), &unsyncedReport); err != nil {
		t.Fatalf("decode unsynced search JSON: %v\n%s", err, unsyncedOut)
	}
	if unsyncedReport.AbsenceStatus != "unverified_unsynced" || unsyncedReport.Cache.Synced || !unsyncedReport.Cache.Stale {
		t.Fatalf("unsynced search did not flag unsynced cache: %#v", unsyncedReport)
	}
	if len(unsyncedReport.Warnings) == 0 || !strings.Contains(unsyncedErr, "never been synced") {
		t.Fatalf("missing unsynced warnings: json=%v stderr=%q", unsyncedReport.Warnings, unsyncedErr)
	}

	// 2. Full sync captures active + outdated + refunded.
	syncOut, syncErr := runCLICapturingStderr(t, cli.Options{
		BaseURL:    server.URL,
		Cookie:     "fixture-cookie-header",
		HTTPClient: server.Client(),
		DBPath:     dbPath,
		Now:        func() time.Time { return now },
	}, "sync", "--json")
	if syncErr != "" {
		t.Fatalf("unexpected sync stderr: %q", syncErr)
	}
	if !strings.Contains(syncOut, `"synced": 3`) || !strings.Contains(syncOut, `"includes_refunded": true`) || !strings.Contains(syncOut, `"refunded": 1`) {
		t.Fatalf("unexpected sync JSON: %s", syncOut)
	}

	// 3. Fresh search surfaces refunded Poppy AI with refund date and zero staleness warnings.
	searchJSON, searchErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return now.Add(5 * time.Minute) },
	}, "search", "poppy", "--json")
	if searchErr != "" {
		t.Fatalf("fresh full cache emitted unexpected stderr warnings: %q", searchErr)
	}
	var foundReport struct {
		Count         int               `json:"count"`
		AbsenceStatus string            `json:"absence_status"`
		Warnings      []string          `json:"warnings"`
		Products      []appsumo.Product `json:"products"`
	}
	if err := json.Unmarshal([]byte(searchJSON), &foundReport); err != nil {
		t.Fatalf("decode search JSON: %v", err)
	}
	if foundReport.Count != 1 || foundReport.AbsenceStatus != "matched" || len(foundReport.Warnings) != 0 {
		t.Fatalf("unexpected fresh search report: %#v", foundReport)
	}
	if foundReport.Products[0].Status != "refunded" || foundReport.Products[0].RefundDate() != "2026-10-15T07:17:30-05:00" {
		t.Fatalf("refunded product fields missing: %#v", foundReport.Products[0])
	}

	// Text search prints refunded_on=<date>.
	searchText, _ := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return now.Add(5 * time.Minute) },
	}, "search", "poppy")
	if !strings.Contains(searchText, "refunded_on=2026-10-15T07:17:30-05:00") {
		t.Fatalf("text search did not show refund date: %q", searchText)
	}

	// Fresh miss distinguishes confirmed_absent.
	absentJSON, absentErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return now.Add(5 * time.Minute) },
	}, "search", "definitely-not-bought", "--json")
	if absentErr != "" || !strings.Contains(absentJSON, `"absence_status": "confirmed_absent"`) {
		t.Fatalf("fresh absent search wrong: err=%q json=%s", absentErr, absentJSON)
	}

	// 4. Advance clock 10 days -> staleness gate fires on search, portfolio, sql(products), and status!
	later := now.Add(10 * 24 * time.Hour)
	staleSearchJSON, staleSearchErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later },
	}, "search", "definitely-not-bought", "--json")
	if !strings.Contains(staleSearchJSON, `"absence_status": "unverified_stale_cache"`) ||
		!strings.Contains(staleSearchJSON, `"stale": true`) ||
		!strings.Contains(staleSearchErr, "cache is stale") {
		t.Fatalf("staleness gate missed on search: err=%q json=%s", staleSearchErr, staleSearchJSON)
	}

	stalePortJSON, stalePortErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later },
	}, "portfolio", "--json")
	if !strings.Contains(stalePortJSON, `"stale": true`) ||
		!strings.Contains(stalePortJSON, `"refunded": 1`) ||
		!strings.Contains(stalePortJSON, `"newest_refund": "2026-10-15T07:17:30-05:00"`) ||
		!strings.Contains(stalePortErr, "cache is stale") {
		t.Fatalf("staleness gate or refund summary missed on portfolio: err=%q json=%s", stalePortErr, stalePortJSON)
	}

	sqlOut, sqlErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later },
	}, "sql", "select count(*) as cnt from products", "--json")
	if !strings.Contains(sqlOut, `"cnt": "3"`) || !strings.Contains(sqlErr, "cache is stale") {
		t.Fatalf("staleness gate missed on sql(products): err=%q out=%s", sqlErr, sqlOut)
	}

	// SQL querying deals only must NOT emit buyer products staleness warning.
	_, sqlDealsErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later },
	}, "sql", "select count(*) as cnt from deals", "--json")
	if strings.Contains(sqlDealsErr, "cache is stale") {
		t.Fatalf("sql(deals) emitted false buyer staleness warning: %q", sqlDealsErr)
	}

	statusJSON, statusErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later },
	}, "status", "--json")
	if !strings.Contains(statusJSON, `"stale": true`) || !strings.Contains(statusErr, "cache is stale") {
		t.Fatalf("status command missed staleness warning: err=%q json=%s", statusErr, statusJSON)
	}

	// 5. Partial sync (active only) marks includes_refunded=false and warns on missing items.
	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.RecordSyncMeta(ctx, store.SyncMeta{
		LastSyncedAt:     later,
		SyncedCount:      1,
		DeclaredTotal:    1,
		Filters:          "active",
		IncludesRefunded: false,
	}); err != nil {
		t.Fatalf("RecordSyncMeta: %v", err)
	}
	_ = db.Close()

	partialJSON, partialErr := runCLICapturingStderr(t, cli.Options{
		DBPath: dbPath,
		Now:    func() time.Time { return later.Add(time.Minute) },
	}, "search", "definitely-not-bought", "--json")
	if !strings.Contains(partialJSON, `"absence_status": "unverified_incomplete_cache"`) ||
		!strings.Contains(partialErr, "without refunded/outdated products") {
		t.Fatalf("partial-cache gate missed: err=%q json=%s", partialErr, partialJSON)
	}
}

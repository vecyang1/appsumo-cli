package appsumo_test

import (
	"testing"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
)

// liveShapedAccount reproduces what a real account returns: is_redeemed false on
// every row, including the products the buyer has plainly redeemed, plus the two
// AppSumo Plus subscription rows that legitimately carry no redeem_date.
func liveShapedAccount() []appsumo.Product {
	return []appsumo.Product{
		{Name: "Growify", Slug: "growify", Status: "activated", PlanName: "Tier 1",
			PurchaseDate: "2025-11-24", RedeemDate: "2025-11-25", IsRedeemed: false,
			HasActiveLicense: true, CanTransferLicense: true, IsRefundable: false},
		{Name: "Buildfast", Slug: "buildfast", Status: "expired", PlanName: "Tier 2",
			PurchaseDate: "2023-05-05", RedeemDate: "2023-05-06", IsRedeemed: false},
		{Name: "AppSumo Plus Yearly Plan", Status: "expired",
			PurchaseDate: "2023-05-05", RedeemDate: nil, IsRedeemed: false},
		{Name: "Neverused", Slug: "neverused", Status: "activated", PlanName: "Tier 1",
			PurchaseDate: "2026-08-01", RedeemDate: nil, IsRedeemed: false},
	}
}

// TestSummariseDerivesRedemptionFromDateNotFlag is the guard for the defect that
// makes this rollup worth having: is_redeemed reads false on all 70 products of
// a live account, including all 36 the buyer activated. Keying on it reports an
// action list of 70 items that do not exist.
func TestSummariseDerivesRedemptionFromDateNotFlag(t *testing.T) {
	summary := appsumo.Summarise(liveShapedAccount())

	if summary.Products != 4 {
		t.Fatalf("counted %d products, want 4", summary.Products)
	}
	if got := summary.ByRedemption[string(appsumo.Redeemed)]; got != 2 {
		t.Fatalf("redeemed = %d, want 2 (the two carrying a redeem_date)", got)
	}
	if got := summary.ByRedemption[string(appsumo.NotRedeemable)]; got != 1 {
		t.Fatalf("not_redeemable = %d, want 1 (the AppSumo Plus subscription)", got)
	}
	if got := summary.ByRedemption[string(appsumo.AwaitingRedeem)]; got != 1 {
		t.Fatalf("awaiting_redemption = %d, want 1", got)
	}

	// The action list is the number a buyer would act on. Reading is_redeemed
	// would have put all four rows here.
	if len(summary.AwaitingRedemption) != 1 || summary.AwaitingRedemption[0].Slug != "neverused" {
		t.Fatalf("action list wrong: %#v", summary.AwaitingRedemption)
	}
	if !hasWarningContaining(summary.Warnings, "is_redeemed is false on 2 products") {
		t.Fatalf("the flag/date disagreement was not reported: %v", summary.Warnings)
	}
}

// An expired product cannot still be redeemed, and a membership subscription was
// never redeemable. Neither belongs on a to-do list.
func TestSummariseKeepsUnredeemableProductsOffTheActionList(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{Name: "Long Gone", Slug: "gone", Status: "expired", RedeemDate: nil},
		{Name: "AppSumo Plus Yearly Plan", Status: "activated", RedeemDate: nil},
	})
	if len(summary.AwaitingRedemption) != 0 {
		t.Fatalf("unredeemable products reached the action list: %#v", summary.AwaitingRedemption)
	}
}

// A healthy account emits no warnings. Without this the warning is untestable as
// a signal: one that fires on every input is noise a reader learns to skip.
//
// The licensing flags are present here because live products always carry them.
// A fixture that omitted them would be asserting silence about a state the API
// does not actually produce.
func TestSummariseIsSilentWhenTheFlagAgrees(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{Name: "Growify", Slug: "growify", Status: "activated",
			RedeemDate: "2025-11-25", IsRedeemed: true,
			HasActiveLicense: true, CanTransferLicense: true, IsRefundable: false},
		{Name: "Neverused", Slug: "neverused", Status: "activated",
			RedeemDate: nil, IsRedeemed: false,
			HasActiveLicense: false, CanTransferLicense: false, IsRefundable: false},
	})
	if len(summary.Warnings) != 0 {
		t.Fatalf("healthy account emitted warnings: %v", summary.Warnings)
	}
}

// If AppSumo ever starts populating is_redeemed, the disagreement must surface
// rather than being silently outvoted by the derivation.
func TestSummariseReportsDriftInBothDirections(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{Name: "Flagged", Slug: "flagged", Status: "activated",
			RedeemDate: nil, IsRedeemed: true},
	})
	if !hasWarningContaining(summary.Warnings, "is_redeemed is true on 1 products with no redeem_date") {
		t.Fatalf("reverse drift was not reported: %v", summary.Warnings)
	}
}

func TestSummariseCountsLicensingAndRefundWindow(t *testing.T) {
	summary := appsumo.Summarise(liveShapedAccount())
	if summary.ActiveLicenses != 1 {
		t.Fatalf("active licenses = %d, want 1", summary.ActiveLicenses)
	}
	if summary.Transferable != 1 {
		t.Fatalf("transferable = %d, want 1", summary.Transferable)
	}
	if summary.Refundable != 0 {
		t.Fatalf("refundable = %d, want 0", summary.Refundable)
	}
	if summary.OldestPurchase != "2023-05-05" || summary.NewestPurchase != "2026-08-01" {
		t.Fatalf("purchase range wrong: %s to %s", summary.OldestPurchase, summary.NewestPurchase)
	}
}

// AppSumo encodes these flags as a bool on one endpoint and a string or number
// on another. A rollup that only understands one of them undercounts silently.
func TestSummariseReadsFlagsInEveryEncodingAppSumoUses(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{Name: "A", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: true, CanTransferLicense: true,
			HasActiveLicense: true, IsRefundable: false},
		{Name: "B", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: "True", CanTransferLicense: "True",
			HasActiveLicense: "False", IsRefundable: "False"},
		{Name: "C", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: float64(1), CanTransferLicense: float64(1),
			HasActiveLicense: float64(0), IsRefundable: float64(0)},
		// "False" must read as false, so this row carries no redeem_date either;
		// otherwise the flag and the date genuinely disagree and the warning is
		// correct rather than spurious.
		{Name: "D", Status: "activated", RedeemDate: nil, IsRedeemed: "False", CanTransferLicense: "False",
			HasActiveLicense: false, IsRefundable: false},
	})
	if summary.Transferable != 3 {
		t.Fatalf("transferable = %d, want 3; a flag encoding was not understood", summary.Transferable)
	}
	if len(summary.Warnings) != 0 {
		t.Fatalf("all four rows agree with their redeem_date but warnings fired: %v", summary.Warnings)
	}
}

func TestSummariseSaysWhenThereIsNothingToSummarise(t *testing.T) {
	summary := appsumo.Summarise(nil)
	if !hasWarningContaining(summary.Warnings, "run `appsumo sync` first") {
		t.Fatalf("an empty account gave no remedy: %v", summary.Warnings)
	}
}

// TestSummariseReportsUnreadableLicensingFlags is the guard for a headline count
// that would otherwise understate silently. If AppSumo renames or drops one of
// these fields it decodes into a nil `any` with no error, boolOf answers false,
// and "22 active licenses" quietly becomes "0 active licenses" — a specific,
// plausible, wrong number the user would act on.
func TestSummariseReportsUnreadableLicensingFlags(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		// has_active_license absent, as a rename presents it.
		{Name: "Renamed", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: true,
			CanTransferLicense: true, IsRefundable: false},
		{Name: "Fine", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: true,
			HasActiveLicense: true, CanTransferLicense: true, IsRefundable: false},
	})

	if summary.ActiveLicenses != 1 {
		t.Fatalf("active licenses = %d, want the 1 that was actually readable", summary.ActiveLicenses)
	}
	if !hasWarningContaining(summary.Warnings, "has_active_license was unreadable on 1 of 2 products") {
		t.Fatalf("an unreadable headline flag was not reported: %v", summary.Warnings)
	}
	if hasWarningContaining(summary.Warnings, "can_transfer_license was unreadable") {
		t.Fatalf("a readable flag was reported as unreadable: %v", summary.Warnings)
	}
}

// A stated false is an answer and must not be confused with an absent field.
func TestSummariseTreatsAStatedFalseAsReadable(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{Name: "Explicit", Status: "activated", RedeemDate: "2025-01-01", IsRedeemed: true,
			HasActiveLicense: false, CanTransferLicense: "false", IsRefundable: float64(0)},
	})
	if summary.ActiveLicenses != 0 || summary.Transferable != 0 || summary.Refundable != 0 {
		t.Fatalf("stated falses were counted: %#v", summary)
	}
	if len(summary.Warnings) != 0 {
		t.Fatalf("stated falses were reported as unreadable: %v", summary.Warnings)
	}
}

func TestSummariseCountsRefundedAndOutdatedWithoutFalseRedemptionDrift(t *testing.T) {
	summary := appsumo.Summarise([]appsumo.Product{
		{
			Name: "RefundedApp", Slug: "refunded-app", Status: "refunded", PlanName: "License Tier 1",
			PurchaseDate: "2026-08-17T02:37:51Z", RedeemDate: "2026-10-16T02:37:51Z",
			IsRedeemed: 0, IsRefunded: true, DateRefunded: "2026-10-15T07:17:30-05:00",
			HasActiveLicense: false, CanTransferLicense: false, IsRefundable: false,
		},
		{
			Name: "OlderRefund", Slug: "older-refund", Status: "refunded", PlanName: "Tier 1",
			PurchaseDate: "2025-10-03T16:42:32Z", RedeemDate: "2025-12-02T16:42:32Z",
			IsRedeemed: 0, IsRefunded: true, DateRefunded: "2025-11-15T21:18:47-06:00",
			HasActiveLicense: false, CanTransferLicense: false, IsRefundable: false,
		},
		{
			Name: "OutdatedApp", Slug: "outdated-app", Status: "outdated", PlanName: "Tier 1",
			PurchaseDate: "2024-06-13T16:31:32Z", RedeemDate: "2024-08-12T16:31:32Z",
			IsRedeemed: true, IsRefunded: false,
			HasActiveLicense: false, CanTransferLicense: false, IsRefundable: false,
		},
	})

	if summary.Refunded != 2 {
		t.Fatalf("refunded = %d, want 2", summary.Refunded)
	}
	if summary.Outdated != 1 {
		t.Fatalf("outdated = %d, want 1", summary.Outdated)
	}
	if summary.ByStatus["refunded"] != 2 || summary.ByStatus["outdated"] != 1 {
		t.Fatalf("unexpected by_status: %#v", summary.ByStatus)
	}
	if summary.NewestRefund != "2026-10-15T07:17:30-05:00" {
		t.Fatalf("newest_refund = %q, want 2026-10-15T07:17:30-05:00", summary.NewestRefund)
	}
	if summary.ByRedemption[string(appsumo.NotRedeemable)] != 2 {
		t.Fatalf("refunded products should be not_redeemable even when redeem_date is set: %#v", summary.ByRedemption)
	}
	if len(summary.AwaitingRedemption) != 0 {
		t.Fatalf("refunded products must not reach awaiting_redemption: %#v", summary.AwaitingRedemption)
	}
	if len(summary.Warnings) != 0 {
		t.Fatalf("refunded rows triggered unexpected warnings: %v", summary.Warnings)
	}
}

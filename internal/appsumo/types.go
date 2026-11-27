package appsumo

import (
	"fmt"
	"strings"
)

const (
	ProductFilterAll         = "all"
	ProductFilterActive      = "active"
	ProductFilterNotRedeemed = "not-redeemed"
	ProductFilterOutdated    = "outdated"
	ProductFilterRefunded    = "refunded"
)

// FullAccountProductFilters lists the disjoint AppSumo account product filter
// buckets whose union covers every buyer lifecycle state. AppSumo's
// /api/v2/account/products/ endpoint defaults to f=active (and ignores f=all),
// silently omitting outdated and refunded rows unless queried explicitly.
var FullAccountProductFilters = []string{
	ProductFilterActive,
	ProductFilterOutdated,
	ProductFilterRefunded,
}

// ValidateProductFilter normalizes and validates a buyer product filter name.
func ValidateProductFilter(filter string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(filter))
	if normalized == "" || normalized == ProductFilterAll {
		return ProductFilterAll, nil
	}
	switch normalized {
	case ProductFilterActive, ProductFilterNotRedeemed, ProductFilterOutdated, ProductFilterRefunded:
		return normalized, nil
	default:
		return "", fmt.Errorf("unsupported product filter %q (valid: all, active, not-redeemed, outdated, refunded)", filter)
	}
}

type Product struct {
	ID                        any    `json:"id"`
	UUID                      string `json:"uuid"`
	InvoiceUUID               string `json:"invoice_uuid"`
	Image                     string `json:"image"`
	Name                      string `json:"name"`
	Slug                      string `json:"slug"`
	Status                    string `json:"status"`
	PlanName                  string `json:"plan_name"`
	PlanID                    any    `json:"plan_id"`
	PlanHelpText              string `json:"plan_help_text"`
	RedeemText                string `json:"redeem_text"`
	IsRefunded                any    `json:"is_refunded"`
	DateRefunded              any    `json:"date_refunded"`
	IsRedeemed                any    `json:"is_redeemed"`
	IsBundle                  any    `json:"is_bundle"`
	HasActiveLicense          any    `json:"has_active_license"`
	CanActivateLicense        any    `json:"can_activate_license"`
	CanEnhanceOrReduceLicense any    `json:"can_enhance_or_reduce_license"`
	CanTransferLicense        any    `json:"can_transfer_license"`
	HasBeenTransferred        any    `json:"has_been_transferred"`
	IsRefundable              any    `json:"is_refundable"`
	ShowRefundLicenseOption   any    `json:"show_refund_license_option"`
	UseLicensing              any    `json:"use_licensing"`
	PurchaseDate              string `json:"purchase_date"`
	RedeemDate                any    `json:"redeem_date"`
	PlanStackCount            any    `json:"plan_stack_count"`
	LicenseV2Status           string `json:"license_v2_status"`
	Webinar                   any    `json:"webinar"`
	IsPlusProduct             any    `json:"is_plus_product"`
	SupportEmail              string `json:"support_email"`
	TransferDate              any    `json:"transfer_date"`
	AddonDeals                any    `json:"addon_deals"`
}

// RefundDate returns the trimmed refund timestamp string if present.
func (p Product) RefundDate() string {
	return strings.TrimSpace(stringOf(p.DateRefunded))
}

// IsRefundedProduct reports whether the product is refunded based on status,
// is_refunded flag, or a populated date_refunded field.
func (p Product) IsRefundedProduct() bool {
	if strings.EqualFold(strings.TrimSpace(p.Status), "refunded") {
		return true
	}
	if boolOf(p.IsRefunded) {
		return true
	}
	return p.RefundDate() != ""
}

// EffectiveStatus returns a normalized lifecycle status string.
func (p Product) EffectiveStatus() string {
	if p.IsRefundedProduct() {
		return "refunded"
	}
	status := strings.TrimSpace(p.Status)
	if status == "" {
		return "unknown"
	}
	return status
}

// DedupKey uniquely identifies a buyer product row across filter buckets.
func (p Product) DedupKey() string {
	if u := strings.TrimSpace(p.UUID); u != "" {
		return "uuid:" + u
	}
	return fmt.Sprintf("id:%v|slug:%s|date:%s|name:%s", p.ID, strings.TrimSpace(p.Slug), strings.TrimSpace(p.PurchaseDate), strings.TrimSpace(p.Name))
}

type ProductsEnvelope struct {
	Products                  ProductsPage   `json:"products"`
	AlternativeSKURedemptions map[string]any `json:"alternative_sku_redemptions"`
}

type ProductsPage struct {
	Count    int       `json:"count"`
	Next     *string   `json:"next"`
	Previous *string   `json:"previous"`
	Results  []Product `json:"results"`
}

type AuthStatus struct {
	HasCookie     bool `json:"has_cookie"`
	Authenticated bool `json:"authenticated"`

	Email      string `json:"-"`
	CustomerID string `json:"-"`
}

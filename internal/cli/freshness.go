package cli

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/store"
)

// DefaultStaleAfter is the default age threshold before local buyer product
// cache reads emit a staleness warning.
const DefaultStaleAfter = 24 * time.Hour

// CacheFreshness describes the freshness and lifecycle completeness of the
// local SQLite buyer products cache.
type CacheFreshness struct {
	LastSyncedAt     string `json:"last_synced_at,omitempty"`
	AgeSeconds       *int64 `json:"age_seconds,omitempty"`
	AgeHuman         string `json:"age_human,omitempty"`
	StaleAfter       string `json:"stale_after"`
	Synced           bool   `json:"synced"`
	Stale            bool   `json:"stale"`
	IncludesRefunded bool   `json:"includes_refunded"`
	Filters          string `json:"filters,omitempty"`
	Inferred         bool   `json:"inferred,omitempty"`
}

func (rt *runtime) now() time.Time {
	if rt.options.Now != nil {
		return rt.options.Now().UTC()
	}
	return time.Now().UTC()
}

func (rt *runtime) staleAfter() (time.Duration, error) {
	if strings.TrimSpace(rt.staleAfterRaw) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(rt.staleAfterRaw))
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("invalid --stale-after duration %q (expected positive Go duration like 24h or 168h)", rt.staleAfterRaw)
		}
		return d, nil
	}
	if rt.options.StaleAfter > 0 {
		return rt.options.StaleAfter, nil
	}
	if env := strings.TrimSpace(os.Getenv("APPSUMO_STALE_AFTER")); env != "" {
		d, err := time.ParseDuration(env)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("invalid APPSUMO_STALE_AFTER duration %q (expected positive Go duration like 24h or 168h)", env)
		}
		return d, nil
	}
	return DefaultStaleAfter, nil
}

func evaluateProductsFreshness(meta *store.SyncMeta, now time.Time, staleAfter time.Duration) (CacheFreshness, []string) {
	fresh := CacheFreshness{
		StaleAfter: staleAfter.String(),
	}
	if meta == nil {
		fresh.Synced = false
		fresh.Stale = true
		return fresh, []string{
			"local buyer products cache has never been synced; run `appsumo sync` before treating empty results as absent",
		}
	}

	age := now.UTC().Sub(meta.LastSyncedAt.UTC())
	if age < 0 {
		age = 0
	}
	ageSecs := int64(age.Seconds())
	ageHuman := formatAge(age)

	fresh.Synced = true
	fresh.LastSyncedAt = meta.LastSyncedAt.UTC().Format(time.RFC3339)
	fresh.AgeSeconds = &ageSecs
	fresh.AgeHuman = ageHuman
	fresh.Stale = age > staleAfter
	fresh.IncludesRefunded = meta.IncludesRefunded
	fresh.Filters = meta.Filters
	fresh.Inferred = meta.Inferred

	var warnings []string
	if fresh.Stale {
		warnings = append(warnings, fmt.Sprintf(
			"local buyer products cache is stale (last synced %s, %s ago; threshold %s); run `appsumo sync` to refresh",
			fresh.LastSyncedAt, ageHuman, staleAfter))
	}
	if !fresh.IncludesRefunded {
		warnings = append(warnings,
			"local buyer products cache was synced without refunded/outdated products; run `appsumo sync` to capture all lifecycle states")
	}
	return fresh, warnings
}

func absenceStatus(matchCount int, fresh CacheFreshness) string {
	if matchCount > 0 {
		return "matched"
	}
	if !fresh.Synced {
		return "unverified_unsynced"
	}
	if fresh.Stale {
		return "unverified_stale_cache"
	}
	if !fresh.IncludesRefunded {
		return "unverified_incomplete_cache"
	}
	return "confirmed_absent"
}

func absenceWarning(query string, matchCount int, fresh CacheFreshness) string {
	if matchCount > 0 {
		return ""
	}
	switch absenceStatus(matchCount, fresh) {
	case "unverified_unsynced":
		return fmt.Sprintf("no match for %q in unsynced local cache; absence is NOT confirmed — run `appsumo sync`", query)
	case "unverified_stale_cache":
		return fmt.Sprintf("no match for %q in stale local cache (last synced %s, %s ago); absence is NOT confirmed — run `appsumo sync`", query, fresh.LastSyncedAt, fresh.AgeHuman)
	case "unverified_incomplete_cache":
		return fmt.Sprintf("no match for %q in partial local cache (refunded/outdated products missing); absence is NOT confirmed — run `appsumo sync`", query)
	default:
		return ""
	}
}

func emitWarnings(errOut io.Writer, warnings []string) error {
	for _, warning := range warnings {
		if _, err := fmt.Fprintf(errOut, "warning: %s\n", warning); err != nil {
			return err
		}
	}
	return nil
}

func formatAge(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		hours := int(d.Hours())
		mins := int(d.Minutes()) % 60
		if mins == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh%dm", hours, mins)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	if hours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd %dh", days, hours)
}

var productsTablePattern = regexp.MustCompile(`(?i)\bproducts\b`)

func sqlReferencesProducts(query string) bool {
	return productsTablePattern.MatchString(query)
}

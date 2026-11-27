package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	"github.com/vecyang1/appsumo-cli/internal/redact"
	"github.com/vecyang1/appsumo-cli/internal/store"

	"github.com/spf13/cobra"
)

type Options struct {
	BaseURL    string
	Cookie     string
	CookieFile string
	DBPath     string
	StaleAfter time.Duration
	Now        func() time.Time
	Out        io.Writer
	Err        io.Writer
	HTTPClient *http.Client
}

type runtime struct {
	options       Options
	asJSON        bool
	staleAfterRaw string
}

func NewRoot(options Options) *cobra.Command {
	if options.Out == nil {
		options.Out = os.Stdout
	}
	if options.Err == nil {
		options.Err = os.Stderr
	}
	rt := &runtime{options: options}

	cmd := &cobra.Command{
		Use:           "appsumo",
		Short:         "Read-only AppSumo buyer-account CLI",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.SetOut(options.Out)
	cmd.SetErr(options.Err)
	cmd.PersistentFlags().BoolVar(&rt.asJSON, "json", false, "Output JSON")
	cmd.PersistentFlags().StringVar(&rt.options.BaseURL, "base-url", options.BaseURL, "AppSumo base URL")
	cmd.PersistentFlags().StringVar(&rt.options.CookieFile, "cookie-file", options.CookieFile, "Ignored local file containing a Cookie header")
	cmd.PersistentFlags().StringVar(&rt.options.DBPath, "db", options.DBPath, "SQLite database path")
	cmd.PersistentFlags().StringVar(&rt.staleAfterRaw, "stale-after", "", "Local buyer cache freshness threshold (default 24h, e.g. 24h or 168h)")

	cmd.AddCommand(rt.authCmd())
	cmd.AddCommand(rt.productsCmd())
	cmd.AddCommand(rt.portfolioCmd())
	cmd.AddCommand(rt.dealsCmd())
	cmd.AddCommand(rt.reviewsCmd())
	cmd.AddCommand(rt.questionsCmd())
	cmd.AddCommand(rt.scrapeCmd())
	cmd.AddCommand(rt.syncCmd())
	cmd.AddCommand(rt.searchCmd())
	cmd.AddCommand(rt.sqlCmd())
	cmd.AddCommand(rt.statusCmd())
	return cmd
}

func (rt *runtime) authCmd() *cobra.Command {
	auth := &cobra.Command{Use: "auth", Short: "Authentication helpers"}
	status := &cobra.Command{
		Use:   "status",
		Short: "Check AppSumo session status without printing credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := rt.client()
			if err != nil {
				return err
			}
			status, err := client.AuthStatus(cmd.Context())
			if err != nil {
				return err
			}
			if rt.asJSON {
				return writeJSON(cmd.OutOrStdout(), status)
			}
			if status.Authenticated {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "authenticated")
			} else {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "not authenticated")
			}
			return err
		},
	}
	auth.AddCommand(status)
	return auth
}

func (rt *runtime) productsCmd() *cobra.Command {
	products := &cobra.Command{Use: "products", Short: "Read AppSumo buyer products"}

	var listFilter, listStatus string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List live products across all lifecycle states (or a specific filter)",
		RunE: func(cmd *cobra.Command, args []string) error {
			items, _, normalized, err := rt.fetchProductsByFilter(cmd.Context(), listFilter)
			if err != nil {
				return err
			}
			if normalized != appsumo.ProductFilterAll && normalized != appsumo.ProductFilterRefunded {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "note: filtered to %q (refunded products excluded); pass --filter all for full account history\n", normalized); err != nil {
					return err
				}
			}
			items = filterProductsByStatus(items, listStatus)
			return rt.writeProducts(cmd.OutOrStdout(), items)
		},
	}
	listCmd.Flags().StringVar(&listFilter, "filter", appsumo.ProductFilterAll, "AppSumo filter bucket: all, active, not-redeemed, outdated, or refunded")
	listCmd.Flags().StringVar(&listStatus, "status", "", "Filter returned products by status (e.g. activated, inactive, expired, outdated, refunded)")
	products.AddCommand(listCmd)

	var searchFilter, searchStatus string
	searchCmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search live products across all lifecycle states",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			items, _, normalized, err := rt.fetchProductsByFilter(cmd.Context(), searchFilter)
			if err != nil {
				return err
			}
			if normalized != appsumo.ProductFilterAll && normalized != appsumo.ProductFilterRefunded {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "note: filtered to %q (refunded products excluded); pass --filter all for full account history\n", normalized); err != nil {
					return err
				}
			}
			items = filterProductsByStatus(filterProducts(items, args[0]), searchStatus)
			return rt.writeProducts(cmd.OutOrStdout(), items)
		},
	}
	searchCmd.Flags().StringVar(&searchFilter, "filter", appsumo.ProductFilterAll, "AppSumo filter bucket: all, active, not-redeemed, outdated, or refunded")
	searchCmd.Flags().StringVar(&searchStatus, "status", "", "Filter returned products by status (e.g. activated, inactive, expired, outdated, refunded)")
	products.AddCommand(searchCmd)

	var format, exportFilter string
	export := &cobra.Command{
		Use:   "export",
		Short: "Export live products with default secret redaction",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := rt.client()
			if err != nil {
				return err
			}
			switch strings.ToLower(format) {
			case "csv":
				data, err := client.FetchProductsCSVWithFilter(cmd.Context(), exportFilter)
				if err != nil {
					return err
				}
				data, err = redact.CSV(data)
				if err != nil {
					return err
				}
				_, err = cmd.OutOrStdout().Write(data)
				return err
			case "json":
				items, _, err := client.FetchProductsByFilter(cmd.Context(), exportFilter)
				if err != nil {
					return err
				}
				return writeRedactedJSON(cmd.OutOrStdout(), items)
			default:
				return fmt.Errorf("unsupported export format %q", format)
			}
		},
	}
	export.Flags().StringVar(&format, "format", "json", "Export format: json or csv")
	export.Flags().StringVar(&exportFilter, "filter", appsumo.ProductFilterAll, "AppSumo filter bucket: all, active, not-redeemed, outdated, or refunded")
	products.AddCommand(export)
	return products
}

func (rt *runtime) syncCmd() *cobra.Command {
	var filter string
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync live products (including outdated and refunded) into local SQLite",
		RunE: func(cmd *cobra.Command, args []string) error {
			items, total, normalized, err := rt.fetchProductsByFilter(cmd.Context(), filter)
			if err != nil {
				return err
			}
			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()

			syncedAt := rt.now()
			filtersDesc := normalized
			if normalized == appsumo.ProductFilterAll {
				filtersDesc = strings.Join(appsumo.FullAccountProductFilters, ",")
			}
			includesRefunded := normalized == appsumo.ProductFilterAll || normalized == appsumo.ProductFilterRefunded
			meta := store.SyncMeta{
				Key:              "products",
				LastSyncedAt:     syncedAt,
				SyncedCount:      len(items),
				DeclaredTotal:    total,
				Filters:          filtersDesc,
				IncludesRefunded: includesRefunded,
			}
			if err := db.SaveProductSync(cmd.Context(), items, meta); err != nil {
				return err
			}
			byStatus := countProductsByStatus(items)
			if rt.asJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"synced":            len(items),
					"total":             total,
					"filter":            normalized,
					"filters":           filtersDesc,
					"includes_refunded": includesRefunded,
					"synced_at":         syncedAt.Format(time.RFC3339),
					"by_status":         byStatus,
				})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "synced %d products (api total %d; %s)\n", len(items), total, formatStatusCounts(byStatus))
			return err
		},
	}
	cmd.Flags().StringVar(&filter, "filter", appsumo.ProductFilterAll, "AppSumo filter bucket to sync: all, active, not-redeemed, outdated, or refunded")
	return cmd
}

type localSearchReport struct {
	Query         string            `json:"query"`
	Source        string            `json:"source"`
	Count         int               `json:"count"`
	AbsenceStatus string            `json:"absence_status"`
	Cache         CacheFreshness    `json:"cache"`
	Warnings      []string          `json:"warnings"`
	Products      []appsumo.Product `json:"products"`
}

func (rt *runtime) searchCmd() *cobra.Command {
	var (
		dealsOnly bool
		status    string
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search synced products (all statuses including refunded) or deals",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()
			if dealsOnly {
				deals, err := db.SearchDeals(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				report := dealsReport{
					Fetch: dealsFetchInfo{UniqueDeals: len(deals), Sort: "local-deals"},
					Deals: deals,
				}
				return rt.emitDeals(cmd, report)
			}

			staleAfter, err := rt.staleAfter()
			if err != nil {
				return err
			}
			meta, err := db.ProductsSyncMeta(cmd.Context())
			if err != nil {
				return err
			}
			fresh, warnings := evaluateProductsFreshness(meta, rt.now(), staleAfter)

			items, err := db.SearchProductsFiltered(cmd.Context(), args[0], status)
			if err != nil {
				return err
			}
			if items == nil {
				items = []appsumo.Product{}
			}
			if warn := absenceWarning(args[0], len(items), fresh); warn != "" {
				warnings = append(warnings, warn)
			}
			if warnings == nil {
				warnings = []string{}
			}
			if err := emitWarnings(cmd.ErrOrStderr(), warnings); err != nil {
				return err
			}

			absStatus := absenceStatus(len(items), fresh)
			if rt.asJSON {
				return writeRedactedJSON(cmd.OutOrStdout(), localSearchReport{
					Query:         args[0],
					Source:        "local",
					Count:         len(items),
					AbsenceStatus: absStatus,
					Cache:         fresh,
					Warnings:      warnings,
					Products:      items,
				})
			}
			if len(items) == 0 {
				if absStatus == "confirmed_absent" {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "no products matching %q (confirmed absent as of %s)\n", args[0], fresh.LastSyncedAt)
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "no products matching %q (%s)\n", args[0], absStatus)
				return err
			}
			return rt.writeProducts(cmd.OutOrStdout(), items)
		},
	}
	cmd.Flags().BoolVar(&dealsOnly, "deals", false, "Search synced deals catalog instead of owned products")
	cmd.Flags().StringVar(&status, "status", "", "Filter local products by status (default searches all statuses including refunded)")
	return cmd
}

func (rt *runtime) sqlCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sql <select-query>",
		Short: "Run read-only SQL against synced products",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()
			if sqlReferencesProducts(args[0]) {
				staleAfter, err := rt.staleAfter()
				if err != nil {
					return err
				}
				meta, err := db.ProductsSyncMeta(cmd.Context())
				if err != nil {
					return err
				}
				_, warnings := evaluateProductsFreshness(meta, rt.now(), staleAfter)
				if err := emitWarnings(cmd.ErrOrStderr(), warnings); err != nil {
					return err
				}
			}
			rows, err := db.QueryReadOnly(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if rt.asJSON {
				return writeJSON(cmd.OutOrStdout(), rows)
			}
			for _, row := range rows {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), row); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func (rt *runtime) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Aliases: []string{"doctor"},
		Short:   "Inspect local buyer cache freshness, product counts, and cookie readiness",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			staleAfter, err := rt.staleAfter()
			if err != nil {
				return err
			}
			dbPath, err := rt.dbPath()
			if err != nil {
				return err
			}
			db, err := store.Open(cmd.Context(), dbPath)
			if err != nil {
				return err
			}
			defer db.Close()

			meta, err := db.ProductsSyncMeta(cmd.Context())
			if err != nil {
				return err
			}
			byStatus, total, err := db.ProductStatusCounts(cmd.Context())
			if err != nil {
				return err
			}
			fresh, warnings := evaluateProductsFreshness(meta, rt.now(), staleAfter)
			if warnings == nil {
				warnings = []string{}
			}
			if err := emitWarnings(cmd.ErrOrStderr(), warnings); err != nil {
				return err
			}

			cookieVal, cookieErr := rt.cookie()
			hasCookie := cookieErr == nil && strings.TrimSpace(cookieVal) != ""

			if rt.asJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"db_path":    dbPath,
					"has_cookie": hasCookie,
					"products":   total,
					"by_status":  byStatus,
					"cache":      fresh,
					"warnings":   warnings,
				})
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "db             %s\n", dbPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "cookie         %v\n", hasCookie); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "products       %d (%s)\n", total, formatStatusCounts(byStatus)); err != nil {
				return err
			}
			return writeCacheLine(cmd.OutOrStdout(), fresh)
		},
	}
}

func (rt *runtime) fetchProducts(ctx context.Context) ([]appsumo.Product, int, error) {
	items, total, _, err := rt.fetchProductsByFilter(ctx, appsumo.ProductFilterAll)
	return items, total, err
}

func (rt *runtime) fetchProductsByFilter(ctx context.Context, filter string) ([]appsumo.Product, int, string, error) {
	normalized, err := appsumo.ValidateProductFilter(filter)
	if err != nil {
		return nil, 0, "", err
	}
	client, err := rt.client()
	if err != nil {
		return nil, 0, "", err
	}
	items, total, err := client.FetchProductsByFilter(ctx, normalized)
	return items, total, normalized, err
}

func (rt *runtime) client() (*appsumo.Client, error) {
	cookie, err := rt.cookie()
	if err != nil {
		return nil, err
	}
	baseURL := firstNonEmpty(rt.options.BaseURL, os.Getenv("APPSUMO_BASE_URL"), appsumo.DefaultBaseURL)
	return appsumo.NewClient(appsumo.ClientOptions{
		BaseURL:    baseURL,
		Cookie:     cookie,
		HTTPClient: rt.options.HTTPClient,
	}), nil
}

func (rt *runtime) cookie() (string, error) {
	if rt.options.Cookie != "" {
		return strings.TrimSpace(rt.options.Cookie), nil
	}
	if env := os.Getenv("APPSUMO_COOKIE"); env != "" {
		return strings.TrimSpace(env), nil
	}
	if rt.options.CookieFile != "" {
		data, err := os.ReadFile(rt.options.CookieFile)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	return "", nil
}

func (rt *runtime) openStore(ctx context.Context) (*store.DB, error) {
	dbPath, err := rt.dbPath()
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, dbPath)
}

func (rt *runtime) dbPath() (string, error) {
	if rt.options.DBPath != "" {
		return rt.options.DBPath, nil
	}
	if env := os.Getenv("APPSUMO_DB_PATH"); env != "" {
		return env, nil
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	path := filepath.Join(configDir, "appsumo-cli")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", fmt.Errorf("create default database directory %s: %w", path, err)
	}
	return filepath.Join(path, "appsumo.db"), nil
}

func (rt *runtime) writeProducts(out io.Writer, products []appsumo.Product) error {
	if rt.asJSON {
		if products == nil {
			products = []appsumo.Product{}
		}
		return writeJSON(out, products)
	}
	for _, product := range products {
		if refundDate := product.RefundDate(); refundDate != "" {
			if _, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s\trefunded_on=%s\n", product.Name, product.EffectiveStatus(), product.PlanName, product.PurchaseDate, refundDate); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", product.Name, product.EffectiveStatus(), product.PlanName, product.PurchaseDate); err != nil {
			return err
		}
	}
	return nil
}

func filterProducts(products []appsumo.Product, query string) []appsumo.Product {
	query = strings.ToLower(strings.TrimSpace(query))
	var filtered []appsumo.Product
	for _, product := range products {
		haystack := strings.ToLower(strings.Join([]string{
			product.Name,
			product.Slug,
			product.EffectiveStatus(),
			product.PlanName,
			product.SupportEmail,
			product.RefundDate(),
		}, "\n"))
		if strings.Contains(haystack, query) {
			filtered = append(filtered, product)
		}
	}
	return filtered
}

func filterProductsByStatus(products []appsumo.Product, status string) []appsumo.Product {
	normalized := strings.ToLower(strings.TrimSpace(status))
	if normalized == "" || normalized == "all" {
		return products
	}
	var filtered []appsumo.Product
	for _, product := range products {
		if strings.ToLower(product.EffectiveStatus()) == normalized {
			filtered = append(filtered, product)
		}
	}
	return filtered
}

func countProductsByStatus(products []appsumo.Product) map[string]int {
	counts := map[string]int{}
	for _, product := range products {
		counts[product.EffectiveStatus()]++
	}
	return counts
}

func formatStatusCounts(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return strings.Join(parts, " ")
}

func writeCacheLine(out io.Writer, fresh CacheFreshness) error {
	if !fresh.Synced {
		_, err := fmt.Fprintf(out, "%-14s never synced (run `appsumo sync`)\n", "synced")
		return err
	}
	state := "fresh"
	if fresh.Stale {
		state = "STALE"
	}
	scope := "all statuses"
	if !fresh.IncludesRefunded {
		scope = "missing refunded/outdated"
	} else if fresh.Filters != "" {
		scope = fresh.Filters
	}
	_, err := fmt.Fprintf(out, "%-14s %s (%s ago, %s; %s)\n", "synced", fresh.LastSyncedAt, fresh.AgeHuman, state, scope)
	return err
}

func writeJSON(out io.Writer, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(encoded))
	return err
}

func writeRedactedJSON(out io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(encoded, &generic); err != nil {
		return err
	}
	return writeJSON(out, redact.JSONValue(generic))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

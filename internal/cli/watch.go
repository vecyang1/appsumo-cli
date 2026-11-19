package cli

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	"github.com/vecyang1/appsumo-cli/internal/store"
)

type watchRunResult struct {
	Slug              string                    `json:"slug"`
	URL               string                    `json:"url"`
	Title             string                    `json:"title,omitempty"`
	Note              string                    `json:"note,omitempty"`
	NotifyWhenInStock bool                      `json:"notify_when_in_stock"`
	PublicName        string                    `json:"public_name,omitempty"`
	HTTPStatus        int                       `json:"http_status,omitempty"`
	DealStatus        string                    `json:"deal_status,omitempty"`
	InStock           bool                      `json:"in_stock"`
	Price             *float64                  `json:"price,omitempty"`
	OriginalPrice     *float64                  `json:"original_price,omitempty"`
	ActivePlanCount   int                       `json:"active_plan_count"`
	ReviewCount       *int                      `json:"review_count,omitempty"`
	AverageRating     *float64                  `json:"average_rating,omitempty"`
	FounderPostsCount int                       `json:"founder_posts_count"`
	SnapshotAt        string                    `json:"snapshot_at,omitempty"`
	Changes           []store.WatchedDealChange `json:"changes,omitempty"`
	Error             string                    `json:"error,omitempty"`
}

type watchRunReport struct {
	SnapshotAt string                    `json:"snapshot_at"`
	Checked    int                       `json:"checked"`
	Available  int                       `json:"available"`
	Errors     int                       `json:"errors"`
	Warnings   []string                  `json:"warnings"`
	Changes    []store.WatchedDealChange `json:"changes"`
	Results    []watchRunResult          `json:"results"`
}

func (rt *runtime) dealsWatchCmd() *cobra.Command {
	watch := &cobra.Command{
		Use:   "watch",
		Short: "Track individual AppSumo product pages for stock and price changes",
		Long: "Monitor a curated watchlist of AppSumo product pages over time.\n\n" +
			"Checks individual product landing pages via the public unauthenticated client\n" +
			"without reading or sending the AppSumo session cookie, records point-in-time\n" +
			"snapshots in SQLite, and reports stock or price transitions.",
	}
	watch.AddCommand(rt.dealsWatchAddCmd())
	watch.AddCommand(rt.dealsWatchListCmd())
	watch.AddCommand(rt.dealsWatchRemoveCmd())
	watch.AddCommand(rt.dealsWatchRunCmd())
	return watch
}

func (rt *runtime) dealsWatchAddCmd() *cobra.Command {
	var (
		importCSVs []string
		title      string
		note       string
		notify     bool
	)
	cmd := &cobra.Command{
		Use:   "add [<slug-or-url> ...]",
		Short: "Add products or import CSV watchlists to SQLite",
		Long: "Add one or more AppSumo product slugs or URLs to the local watchlist, or import\n" +
			"legacy monitor CSV files via --import-csv (can be passed multiple times).",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && len(importCSVs) == 0 {
				return fmt.Errorf("provide at least one product slug/url or pass --import-csv")
			}

			notifyChanged := cmd.Flags().Changed("notify")
			candidates := make([]store.WatchedDeal, 0, len(args))

			for _, raw := range args {
				slug := appsumo.CleanProductSlug(raw)
				if slug == "" {
					return fmt.Errorf("invalid product slug or url %q", raw)
				}
				candidates = append(candidates, store.WatchedDeal{
					Slug:              slug,
					URL:               canonicalProductURL(slug),
					Title:             oneLine(title),
					Note:              oneLine(note),
					NotifyWhenInStock: notify,
					Source:            "cli",
				})
			}

			for _, path := range importCSVs {
				parsed, err := parseWatchedDealsCSV(path)
				if err != nil {
					return err
				}
				for _, deal := range parsed {
					if notifyChanged {
						deal.NotifyWhenInStock = notify
					}
					if strings.TrimSpace(note) != "" && deal.Note == "" {
						deal.Note = oneLine(note)
					}
					candidates = append(candidates, deal)
				}
			}

			deduped := dedupeWatchedDeals(candidates)
			if len(deduped) == 0 {
				return fmt.Errorf("no valid product slugs or URLs found to watch")
			}

			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()

			if err := db.UpsertWatchedDeals(cmd.Context(), deduped); err != nil {
				return err
			}

			if rt.asJSON {
				return writeRedactedJSON(cmd.OutOrStdout(), map[string]any{
					"added": len(deduped),
					"deals": deduped,
				})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "watched %d product(s)\n", len(deduped))
			return err
		},
	}
	cmd.Flags().StringArrayVar(&importCSVs, "import-csv", nil, "Import product URLs from CSV file (repeatable)")
	cmd.Flags().StringVar(&title, "title", "", "Optional display title for positional product arguments")
	cmd.Flags().StringVar(&note, "note", "", "Optional note for watched product(s)")
	cmd.Flags().BoolVar(&notify, "notify", false, "Flag product for stock availability notifications")
	return cmd
}

func (rt *runtime) dealsWatchListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List watched AppSumo product pages and latest status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()

			items, err := db.ListWatchedDeals(cmd.Context())
			if err != nil {
				return err
			}
			if rt.asJSON {
				return writeRedactedJSON(cmd.OutOrStdout(), map[string]any{
					"count": len(items),
					"deals": items,
				})
			}
			return writeWatchedDealsText(cmd.OutOrStdout(), items)
		},
	}
	return cmd
}

func (rt *runtime) dealsWatchRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <slug-or-url>",
		Short: "Remove a product from the local watchlist",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := appsumo.CleanProductSlug(args[0])
			if slug == "" {
				return fmt.Errorf("invalid product slug or url %q", args[0])
			}

			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()

			removed, err := db.RemoveWatchedDeal(cmd.Context(), slug)
			if err != nil {
				return err
			}
			if !removed {
				return fmt.Errorf("watched deal %q not found", slug)
			}

			if rt.asJSON {
				return writeRedactedJSON(cmd.OutOrStdout(), map[string]any{
					"removed": true,
					"slug":    slug,
				})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "removed %s\n", slug)
			return err
		},
	}
	return cmd
}

func (rt *runtime) dealsWatchRunCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Poll watched product pages and record point-in-time snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := rt.openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer db.Close()

			deals, err := db.ListWatchedDeals(cmd.Context())
			if err != nil {
				return err
			}
			if limit > 0 && limit < len(deals) {
				deals = deals[:limit]
			}

			runAt := time.Now().UTC()
			report := watchRunReport{
				SnapshotAt: runAt.Format(time.RFC3339),
				Warnings:   []string{},
				Changes:    []store.WatchedDealChange{},
				Results:    make([]watchRunResult, 0, len(deals)),
			}

			client := rt.publicClient()
			for _, watched := range deals {
				res := watchRunResult{
					Slug:              watched.Slug,
					URL:               watched.URL,
					Title:             watched.Title,
					Note:              watched.Note,
					NotifyWhenInStock: watched.NotifyWhenInStock,
				}
				check, fetchErr := client.FetchProductDealWithStatus(cmd.Context(), watched.Slug)
				if fetchErr != nil {
					report.Errors++
					warn := fmt.Sprintf("check %s: %v", watched.Slug, fetchErr)
					report.Warnings = append(report.Warnings, warn)
					res.Error = fetchErr.Error()
					report.Results = append(report.Results, res)
					continue
				}

				snap, recErr := db.RecordWatchedDealSnapshot(cmd.Context(), runAt, check)
				if recErr != nil {
					return recErr
				}
				report.SnapshotAt = snap.SnapshotAt

				changes := store.DetectWatchedDealChanges(watched.Latest, snap)
				report.Changes = append(report.Changes, changes...)
				report.Checked++
				if snap.InStock {
					report.Available++
				}

				res.PublicName = check.PublicName
				res.HTTPStatus = snap.HTTPStatus
				res.DealStatus = snap.DealStatus
				res.InStock = snap.InStock
				res.Price = snap.Price
				res.OriginalPrice = snap.OriginalPrice
				res.ActivePlanCount = snap.ActivePlanCount
				res.ReviewCount = snap.ReviewCount
				res.AverageRating = snap.AverageRating
				res.FounderPostsCount = snap.FounderPostsCount
				res.SnapshotAt = snap.SnapshotAt
				res.Changes = changes
				report.Results = append(report.Results, res)
			}

			for _, warn := range report.Warnings {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warn); err != nil {
					return err
				}
			}

			if rt.asJSON {
				if err := writeRedactedJSON(cmd.OutOrStdout(), report); err != nil {
					return err
				}
			} else if err := writeWatchRunText(cmd.OutOrStdout(), report); err != nil {
				return err
			}

			if report.Errors > 0 {
				return fmt.Errorf("%d watched deal check(s) failed", report.Errors)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "Check only the first N watched deals (0 checks all)")
	return cmd
}

func canonicalProductURL(slug string) string {
	return fmt.Sprintf("https://appsumo.com/products/%s/", slug)
}

func dedupeWatchedDeals(deals []store.WatchedDeal) []store.WatchedDeal {
	indexBySlug := make(map[string]int, len(deals))
	out := make([]store.WatchedDeal, 0, len(deals))
	for _, deal := range deals {
		slug := strings.ToLower(appsumo.CleanProductSlug(deal.Slug))
		if slug == "" {
			slug = strings.ToLower(appsumo.CleanProductSlug(deal.URL))
		}
		if slug == "" {
			continue
		}
		deal.Slug = slug
		if deal.URL == "" {
			deal.URL = canonicalProductURL(slug)
		}
		if pos, exists := indexBySlug[slug]; exists {
			if deal.Title != "" {
				out[pos].Title = deal.Title
			}
			if deal.Note != "" {
				out[pos].Note = deal.Note
			}
			if deal.Source != "" {
				out[pos].Source = deal.Source
			}
			out[pos].NotifyWhenInStock = out[pos].NotifyWhenInStock || deal.NotifyWhenInStock
			continue
		}
		indexBySlug[slug] = len(out)
		out = append(out, deal)
	}
	return out
}

func parseWatchedDealsCSV(path string) ([]store.WatchedDeal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read watch CSV %s: %w", path, err)
	}
	content := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	reader := csv.NewReader(strings.NewReader(content))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse watch CSV %s: %w", path, err)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("watch CSV %s is empty", path)
	}

	urlCol, slugCol, titleCol, noteCol, notifyCol := -1, -1, -1, -1, -1
	for idx, col := range records[0] {
		switch strings.ToLower(oneLine(col)) {
		case "links", "link", "url", "urls", "product_url":
			if urlCol == -1 {
				urlCol = idx
			}
		case "slug", "product_slug":
			if slugCol == -1 {
				slugCol = idx
			}
		case "tittle", "title", "product_name", "name":
			if titleCol == -1 {
				titleCol = idx
			}
		case "note", "notes":
			if noteCol == -1 {
				noteCol = idx
			}
		case "to go", "to_go", "notify_when_in_stock", "notify":
			if notifyCol == -1 {
				notifyCol = idx
			}
		}
	}
	if urlCol == -1 && slugCol == -1 {
		return nil, fmt.Errorf("watch CSV %s missing links/url or slug header", path)
	}

	source := filepath.Base(path)
	out := make([]store.WatchedDeal, 0, len(records)-1)
	for _, row := range records[1:] {
		rawURL := cellAt(row, urlCol)
		rawSlug := cellAt(row, slugCol)
		slug := appsumo.CleanProductSlug(firstNonEmpty(rawSlug, rawURL))
		if slug == "" {
			continue
		}
		out = append(out, store.WatchedDeal{
			Slug:              strings.ToLower(slug),
			URL:               canonicalProductURL(strings.ToLower(slug)),
			Title:             cellAt(row, titleCol),
			Note:              cellAt(row, noteCol),
			NotifyWhenInStock: parseWatchNotifyFlag(cellAt(row, notifyCol)),
			Source:            source,
		})
	}
	return out, nil
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return oneLine(row[idx])
}

func parseWatchNotifyFlag(raw string) bool {
	switch strings.ToLower(oneLine(raw)) {
	case "y", "yes", "a", "always", "true", "1", "on":
		return true
	default:
		return false
	}
}

func writeWatchedDealsText(out io.Writer, items []store.WatchedDealStatus) error {
	if _, err := fmt.Fprintf(out, "%d watched deals\n", len(items)); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	for _, item := range items {
		stock := "pending"
		status := "-"
		price := "-"
		if item.Latest != nil {
			if item.Latest.InStock {
				stock = "in_stock"
			} else {
				stock = "out_of_stock"
			}
			status = firstNonEmpty(item.Latest.DealStatus, "-")
			if item.Latest.Price != nil {
				price = fmt.Sprintf("$%.2f", *item.Latest.Price)
			}
		}
		notifyLabel := "-"
		if item.NotifyWhenInStock {
			notifyLabel = "notify"
		}
		label := firstNonEmpty(item.Title, item.Slug)
		if _, err := fmt.Fprintf(out, "%-28s\t%-12s\t%-10s\t%-8s\t%-6s\t%-22s\t%s\n",
			truncate(item.Slug, 28), stock, truncate(status, 10), price, notifyLabel, truncate(label, 22), truncate(item.Note, 36)); err != nil {
			return err
		}
	}
	return nil
}

func writeWatchRunText(out io.Writer, report watchRunReport) error {
	if _, err := fmt.Fprintf(out, "checked %d watched deals (%d available, %d errors, %d changes) at %s\n",
		report.Checked, report.Available, report.Errors, len(report.Changes), report.SnapshotAt); err != nil {
		return err
	}
	if len(report.Results) > 0 {
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}
	for _, r := range report.Results {
		stock := "error"
		status := firstNonEmpty(r.DealStatus, "-")
		price := "-"
		if r.Error == "" {
			if r.InStock {
				stock = "in_stock"
			} else {
				stock = "out_of_stock"
			}
			if r.Price != nil {
				price = fmt.Sprintf("$%.2f", *r.Price)
			}
		} else {
			status = r.Error
		}
		if _, err := fmt.Fprintf(out, "%-28s\tHTTP %-3d\t%-12s\t%-10s\t%s\n",
			truncate(r.Slug, 28), r.HTTPStatus, stock, truncate(status, 10), price); err != nil {
			return err
		}
	}
	return nil
}

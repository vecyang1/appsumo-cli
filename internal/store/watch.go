package store

// Product watchlist and point-in-time status snapshot persistence.
//
// Two tables separate intent from history:
//
//   - watched_deals stores the curated list of slugs/URLs to track, optional
//     human titles/notes, and whether stock recovery should notify.
//   - watched_deal_snapshots appends one row per slug per poll, using
//     snapshotStampFormat so sub-second checks sort lexicographically and
//     price/rating unknowns remain SQL NULL rather than coerced zeroes.

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
)

const watchSchema = `
create table if not exists watched_deals (
	slug text primary key,
	url text not null,
	title text,
	note text,
	notify_when_in_stock integer not null default 0,
	source text,
	created_at text not null,
	updated_at text not null
);

create table if not exists watched_deal_snapshots (
	snapshot_at text not null,
	slug text not null,
	http_status integer not null,
	deal_status text not null,
	in_stock integer not null,
	price real,
	original_price real,
	active_plan_count integer not null,
	review_count integer,
	average_rating real,
	founder_posts_count integer not null,
	primary key (snapshot_at, slug)
);

create index if not exists watched_deal_snapshots_slug_at on watched_deal_snapshots (slug, snapshot_at);
`

// WatchedDeal defines one tracked AppSumo product slug/URL.
type WatchedDeal struct {
	Slug              string `json:"slug"`
	URL               string `json:"url"`
	Title             string `json:"title,omitempty"`
	Note              string `json:"note,omitempty"`
	NotifyWhenInStock bool   `json:"notify_when_in_stock"`
	Source            string `json:"source,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// WatchedDealSnapshot records one public page check for a watched slug.
type WatchedDealSnapshot struct {
	SnapshotAt        string   `json:"snapshot_at"`
	Slug              string   `json:"slug"`
	HTTPStatus        int      `json:"http_status"`
	DealStatus        string   `json:"deal_status"`
	InStock           bool     `json:"in_stock"`
	Price             *float64 `json:"price,omitempty"`
	OriginalPrice     *float64 `json:"original_price,omitempty"`
	ActivePlanCount   int      `json:"active_plan_count"`
	ReviewCount       *int     `json:"review_count,omitempty"`
	AverageRating     *float64 `json:"average_rating,omitempty"`
	FounderPostsCount int      `json:"founder_posts_count"`
}

// WatchedDealStatus combines a watched entry with its most recent check, if any.
type WatchedDealStatus struct {
	WatchedDeal
	Latest *WatchedDealSnapshot `json:"latest,omitempty"`
}

// WatchedDealChange describes a transition detected between consecutive checks.
type WatchedDealChange struct {
	Slug   string `json:"slug"`
	Kind   string `json:"kind"`
	Field  string `json:"field,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// UpsertWatchedDeals inserts or updates tracked AppSumo product slugs.
// Empty title/note/source fields preserve existing non-empty values on conflict.
func (db *DB) UpsertWatchedDeals(ctx context.Context, deals []WatchedDeal) error {
	if len(deals) == 0 {
		return nil
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	stmt, err := tx.PrepareContext(ctx, `insert into watched_deals (
		slug, url, title, note, notify_when_in_stock, source, created_at, updated_at
	) values (?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(slug) do update set
		url=excluded.url,
		title=case when excluded.title <> '' then excluded.title else watched_deals.title end,
		note=case when excluded.note <> '' then excluded.note else watched_deals.note end,
		notify_when_in_stock=excluded.notify_when_in_stock,
		source=case when excluded.source <> '' then excluded.source else watched_deals.source end,
		updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, deal := range deals {
		slug := appsumo.CleanProductSlug(deal.Slug)
		if slug == "" {
			slug = appsumo.CleanProductSlug(deal.URL)
		}
		if slug == "" {
			return fmt.Errorf("watched deal slug is required")
		}
		pageURL := strings.TrimSpace(deal.URL)
		if pageURL == "" {
			pageURL = fmt.Sprintf("https://appsumo.com/products/%s/", slug)
		}
		notifyInt := 0
		if deal.NotifyWhenInStock {
			notifyInt = 1
		}
		if _, err := stmt.ExecContext(
			ctx,
			slug,
			pageURL,
			strings.TrimSpace(deal.Title),
			strings.TrimSpace(deal.Note),
			notifyInt,
			strings.TrimSpace(deal.Source),
			now,
			now,
		); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// RemoveWatchedDeal deletes a watched product by slug or URL and reports whether a row was removed.
func (db *DB) RemoveWatchedDeal(ctx context.Context, slugOrURL string) (bool, error) {
	slug := appsumo.CleanProductSlug(slugOrURL)
	if slug == "" {
		return false, fmt.Errorf("watched deal slug or url is required")
	}
	res, err := db.db.ExecContext(ctx, `delete from watched_deals where slug = ? or lower(slug) = lower(?)`, slug, slug)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// ListWatchedDeals returns every watched deal sorted by slug alongside its latest snapshot.
func (db *DB) ListWatchedDeals(ctx context.Context) ([]WatchedDealStatus, error) {
	rows, err := db.db.QueryContext(ctx, `
		with latest_snap as (
			select
				snapshot_at, slug, http_status, deal_status, in_stock,
				price, original_price, active_plan_count, review_count,
				average_rating, founder_posts_count,
				row_number() over (partition by slug order by snapshot_at desc) as rn
			from watched_deal_snapshots
		)
		select
			w.slug, w.url, w.title, w.note, w.notify_when_in_stock, w.source, w.created_at, w.updated_at,
			s.snapshot_at, s.http_status, s.deal_status, s.in_stock,
			s.price, s.original_price, s.active_plan_count, s.review_count,
			s.average_rating, s.founder_posts_count
		from watched_deals w
		left join latest_snap s on s.slug = w.slug and s.rn = 1
		order by w.slug asc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]WatchedDealStatus, 0)
	for rows.Next() {
		var (
			item              WatchedDealStatus
			title             sql.NullString
			note              sql.NullString
			notifyInt         int
			source            sql.NullString
			snapAt            sql.NullString
			httpStatus        sql.NullInt64
			dealStatus        sql.NullString
			inStock           sql.NullInt64
			price             sql.NullFloat64
			originalPrice     sql.NullFloat64
			activePlanCount   sql.NullInt64
			reviewCount       sql.NullInt64
			averageRating     sql.NullFloat64
			founderPostsCount sql.NullInt64
		)
		if err := rows.Scan(
			&item.Slug, &item.URL, &title, &note, &notifyInt, &source, &item.CreatedAt, &item.UpdatedAt,
			&snapAt, &httpStatus, &dealStatus, &inStock,
			&price, &originalPrice, &activePlanCount, &reviewCount,
			&averageRating, &founderPostsCount,
		); err != nil {
			return nil, err
		}
		item.Title = title.String
		item.Note = note.String
		item.NotifyWhenInStock = notifyInt != 0
		item.Source = source.String

		if snapAt.Valid {
			snap := &WatchedDealSnapshot{
				SnapshotAt:        snapAt.String,
				Slug:              item.Slug,
				HTTPStatus:        int(httpStatus.Int64),
				DealStatus:        dealStatus.String,
				InStock:           inStock.Int64 != 0,
				ActivePlanCount:   int(activePlanCount.Int64),
				FounderPostsCount: int(founderPostsCount.Int64),
			}
			if price.Valid {
				v := price.Float64
				snap.Price = &v
			}
			if originalPrice.Valid {
				v := originalPrice.Float64
				snap.OriginalPrice = &v
			}
			if reviewCount.Valid {
				v := int(reviewCount.Int64)
				snap.ReviewCount = &v
			}
			if averageRating.Valid {
				v := averageRating.Float64
				snap.AverageRating = &v
			}
			item.Latest = snap
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// RecordWatchedDealSnapshot persists one point-in-time status check and returns the saved row.
func (db *DB) RecordWatchedDealSnapshot(ctx context.Context, snapshotAt time.Time, check *appsumo.WatchedDealCheck) (*WatchedDealSnapshot, error) {
	if check == nil || strings.TrimSpace(check.Slug) == "" {
		return nil, fmt.Errorf("watched deal check with slug is required")
	}
	stamp := snapshotAt.UTC().Format(snapshotStampFormat)
	inStockInt := 0
	if check.InStock {
		inStockInt = 1
	}

	_, err := db.db.ExecContext(ctx, `insert into watched_deal_snapshots (
		snapshot_at, slug, http_status, deal_status, in_stock,
		price, original_price, active_plan_count, review_count,
		average_rating, founder_posts_count
	) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(snapshot_at, slug) do update set
		http_status=excluded.http_status,
		deal_status=excluded.deal_status,
		in_stock=excluded.in_stock,
		price=excluded.price,
		original_price=excluded.original_price,
		active_plan_count=excluded.active_plan_count,
		review_count=excluded.review_count,
		average_rating=excluded.average_rating,
		founder_posts_count=excluded.founder_posts_count`,
		stamp,
		check.Slug,
		check.HTTPStatus,
		check.DealStatus,
		inStockInt,
		nullableFloat(check.Price),
		nullableFloat(check.OriginalPrice),
		check.ActivePlanCount,
		nullableInt(check.ReviewCount),
		nullableFloat(check.AverageRating),
		check.FounderPostsCount,
	)
	if err != nil {
		return nil, err
	}

	return &WatchedDealSnapshot{
		SnapshotAt:        stamp,
		Slug:              check.Slug,
		HTTPStatus:        check.HTTPStatus,
		DealStatus:        check.DealStatus,
		InStock:           check.InStock,
		Price:             copyFloatPtr(check.Price),
		OriginalPrice:     copyFloatPtr(check.OriginalPrice),
		ActivePlanCount:   check.ActivePlanCount,
		ReviewCount:       copyIntPtr(check.ReviewCount),
		AverageRating:     copyFloatPtr(check.AverageRating),
		FounderPostsCount: check.FounderPostsCount,
	}, nil
}

// LatestWatchedDealSnapshot fetches the most recent recorded snapshot for one slug, or nil if none exists.
func (db *DB) LatestWatchedDealSnapshot(ctx context.Context, slug string) (*WatchedDealSnapshot, error) {
	row := db.db.QueryRowContext(ctx, `select
		snapshot_at, slug, http_status, deal_status, in_stock,
		price, original_price, active_plan_count, review_count,
		average_rating, founder_posts_count
		from watched_deal_snapshots
		where slug = ?
		order by snapshot_at desc
		limit 1`, appsumo.CleanProductSlug(slug))

	var (
		snap          WatchedDealSnapshot
		inStockInt    int
		price         sql.NullFloat64
		originalPrice sql.NullFloat64
		reviewCount   sql.NullInt64
		averageRating sql.NullFloat64
	)
	if err := row.Scan(
		&snap.SnapshotAt,
		&snap.Slug,
		&snap.HTTPStatus,
		&snap.DealStatus,
		&inStockInt,
		&price,
		&originalPrice,
		&snap.ActivePlanCount,
		&reviewCount,
		&averageRating,
		&snap.FounderPostsCount,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	snap.InStock = inStockInt != 0
	if price.Valid {
		v := price.Float64
		snap.Price = &v
	}
	if originalPrice.Valid {
		v := originalPrice.Float64
		snap.OriginalPrice = &v
	}
	if reviewCount.Valid {
		v := int(reviewCount.Int64)
		snap.ReviewCount = &v
	}
	if averageRating.Valid {
		v := averageRating.Float64
		snap.AverageRating = &v
	}
	return &snap, nil
}

// DetectWatchedDealChanges compares the prior and current snapshots for one watched slug.
func DetectWatchedDealChanges(prev, curr *WatchedDealSnapshot) []WatchedDealChange {
	if curr == nil {
		return nil
	}
	if prev == nil {
		return []WatchedDealChange{{
			Slug:  curr.Slug,
			Kind:  "initial",
			Field: "deal_status",
			After: curr.DealStatus,
		}}
	}

	var changes []WatchedDealChange
	if prev.InStock != curr.InStock {
		kind := "became_unavailable"
		if curr.InStock {
			kind = "became_available"
		}
		changes = append(changes, WatchedDealChange{
			Slug:   curr.Slug,
			Kind:   kind,
			Field:  "in_stock",
			Before: strconv.FormatBool(prev.InStock),
			After:  strconv.FormatBool(curr.InStock),
		})
	}

	if !strings.EqualFold(prev.DealStatus, curr.DealStatus) {
		kind := "status_changed"
		if strings.EqualFold(curr.DealStatus, "not_found") {
			kind = "not_found"
		}
		changes = append(changes, WatchedDealChange{
			Slug:   curr.Slug,
			Kind:   kind,
			Field:  "deal_status",
			Before: prev.DealStatus,
			After:  curr.DealStatus,
		})
	}

	if !strings.EqualFold(prev.DealStatus, "not_found") && !strings.EqualFold(curr.DealStatus, "not_found") {
		beforePrice := optionalPriceString(prev.Price)
		afterPrice := optionalPriceString(curr.Price)
		if beforePrice != afterPrice {
			changes = append(changes, WatchedDealChange{
				Slug:   curr.Slug,
				Kind:   "price_changed",
				Field:  "price",
				Before: beforePrice,
				After:  afterPrice,
			})
		}
	}

	return changes
}

func optionalPriceString(value *float64) string {
	if value == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*value, 'f', 2, 64)
}

func copyFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func copyIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

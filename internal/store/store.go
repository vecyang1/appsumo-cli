package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vecyang1/appsumo-cli/internal/appsumo"
	_ "modernc.org/sqlite"
)

type DB struct {
	db *sql.DB
}

func Open(ctx context.Context, path string) (*DB, error) {
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db := &DB{db: sqlDB}
	if err := db.init(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() error {
	return db.db.Close()
}

// SyncMeta records when a local table was last synced from AppSumo and which
// filter scope was captured.
type SyncMeta struct {
	Key              string    `json:"key"`
	LastSyncedAt     time.Time `json:"last_synced_at"`
	SyncedCount      int       `json:"synced_count"`
	DeclaredTotal    int       `json:"declared_total"`
	Filters          string    `json:"filters"`
	IncludesRefunded bool      `json:"includes_refunded"`
	Inferred         bool      `json:"inferred,omitempty"`
}

func (db *DB) UpsertProducts(ctx context.Context, products []appsumo.Product) error {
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
	if err := upsertProductsTx(ctx, tx, products, time.Now().UTC()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// SaveProductSync atomically upserts buyer products and persists sync freshness
// metadata so local queries can detect stale or partial caches.
func (db *DB) SaveProductSync(ctx context.Context, products []appsumo.Product, meta SyncMeta) error {
	if meta.Key == "" {
		meta.Key = "products"
	}
	if meta.LastSyncedAt.IsZero() {
		meta.LastSyncedAt = time.Now().UTC()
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
	if err := upsertProductsTx(ctx, tx, products, meta.LastSyncedAt); err != nil {
		return err
	}
	if err := writeSyncMetaTx(ctx, tx, meta); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// RecordSyncMeta writes or updates a sync_meta row directly.
func (db *DB) RecordSyncMeta(ctx context.Context, meta SyncMeta) error {
	if meta.Key == "" {
		meta.Key = "products"
	}
	if meta.LastSyncedAt.IsZero() {
		meta.LastSyncedAt = time.Now().UTC()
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
	if err := writeSyncMetaTx(ctx, tx, meta); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func upsertProductsTx(ctx context.Context, tx *sql.Tx, products []appsumo.Product, syncedAt time.Time) error {
	stmt, err := tx.PrepareContext(ctx, `insert into products (
		id, uuid, invoice_uuid, name, slug, status, plan_name, support_email,
		purchase_date, redeem_date, is_refunded, date_refunded, raw_json, updated_at
	) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	on conflict(uuid) do update set
		id=excluded.id,
		invoice_uuid=excluded.invoice_uuid,
		name=excluded.name,
		slug=excluded.slug,
		status=excluded.status,
		plan_name=excluded.plan_name,
		support_email=excluded.support_email,
		purchase_date=excluded.purchase_date,
		redeem_date=excluded.redeem_date,
		is_refunded=excluded.is_refunded,
		date_refunded=excluded.date_refunded,
		raw_json=excluded.raw_json,
		updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	updatedAt := syncedAt.UTC().Format(time.RFC3339)
	for _, product := range products {
		raw, marshalErr := json.Marshal(product)
		if marshalErr != nil {
			return marshalErr
		}
		isRefundedInt := 0
		if product.IsRefundedProduct() {
			isRefundedInt = 1
		}
		if _, err = stmt.ExecContext(ctx,
			fmt.Sprint(product.ID),
			product.UUID,
			product.InvoiceUUID,
			product.Name,
			product.Slug,
			product.EffectiveStatus(),
			product.PlanName,
			product.SupportEmail,
			product.PurchaseDate,
			stringValue(product.RedeemDate),
			isRefundedInt,
			product.RefundDate(),
			string(raw),
			updatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

func writeSyncMetaTx(ctx context.Context, tx *sql.Tx, meta SyncMeta) error {
	includesRefundedInt := 0
	if meta.IncludesRefunded {
		includesRefundedInt = 1
	}
	_, err := tx.ExecContext(ctx, `insert into sync_meta (
		key, last_synced_at, synced_count, declared_total, filters, includes_refunded
	) values (?, ?, ?, ?, ?, ?)
	on conflict(key) do update set
		last_synced_at=excluded.last_synced_at,
		synced_count=excluded.synced_count,
		declared_total=excluded.declared_total,
		filters=excluded.filters,
		includes_refunded=excluded.includes_refunded`,
		meta.Key,
		meta.LastSyncedAt.UTC().Format(time.RFC3339),
		meta.SyncedCount,
		meta.DeclaredTotal,
		meta.Filters,
		includesRefundedInt,
	)
	return err
}

// ProductsSyncMeta returns sync metadata for the local buyer products table.
// When an existing database predates sync_meta, it infers last_synced_at from
// max(products.updated_at) and marks includes_refunded=false unless refunded
// rows are already present.
func (db *DB) ProductsSyncMeta(ctx context.Context) (*SyncMeta, error) {
	var (
		meta        SyncMeta
		rawSyncedAt string
		incRef      int
	)
	err := db.db.QueryRowContext(ctx, `select key, last_synced_at, synced_count, declared_total, filters, includes_refunded
		from sync_meta where key = 'products'`).Scan(
		&meta.Key, &rawSyncedAt, &meta.SyncedCount, &meta.DeclaredTotal, &meta.Filters, &incRef,
	)
	if err == nil {
		parsed, parseErr := time.Parse(time.RFC3339, rawSyncedAt)
		if parseErr != nil {
			return nil, fmt.Errorf("parse sync_meta.last_synced_at %q: %w", rawSyncedAt, parseErr)
		}
		meta.LastSyncedAt = parsed.UTC()
		meta.IncludesRefunded = incRef != 0
		return &meta, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}

	// Legacy database fallback: infer freshness from products.updated_at.
	var (
		count    int
		maxUpd   string
		refCount int
	)
	if err := db.db.QueryRowContext(ctx, `select count(*), coalesce(max(updated_at), ''),
		coalesce(sum(case when lower(status) = 'refunded' or is_refunded = 1 then 1 else 0 end), 0)
		from products`).Scan(&count, &maxUpd, &refCount); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	parsed, parseErr := time.Parse(time.RFC3339, maxUpd)
	if parseErr != nil {
		return nil, nil
	}
	return &SyncMeta{
		Key:              "products",
		LastSyncedAt:     parsed.UTC(),
		SyncedCount:      count,
		DeclaredTotal:    count,
		Filters:          "active (legacy)",
		IncludesRefunded: refCount > 0,
		Inferred:         true,
	}, nil
}

// ProductStatusCounts returns counts per status and total products in SQLite.
func (db *DB) ProductStatusCounts(ctx context.Context) (map[string]int, int, error) {
	rows, err := db.db.QueryContext(ctx, `select coalesce(nullif(trim(status), ''), 'unknown'), count(*) from products group by 1`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	counts := map[string]int{}
	total := 0
	for rows.Next() {
		var status string
		var cnt int
		if err := rows.Scan(&status, &cnt); err != nil {
			return nil, 0, err
		}
		counts[status] = cnt
		total += cnt
	}
	return counts, total, rows.Err()
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func (db *DB) SearchProducts(ctx context.Context, query string) ([]appsumo.Product, error) {
	return db.SearchProductsFiltered(ctx, query, "")
}

// SearchProductsFiltered searches all synced buyer products (including refunded
// and outdated rows by default) and optionally narrows by exact status.
func (db *DB) SearchProductsFiltered(ctx context.Context, query, status string) ([]appsumo.Product, error) {
	like := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
	statusNorm := strings.ToLower(strings.TrimSpace(status))
	var (
		rows *sql.Rows
		err  error
	)
	if statusNorm != "" && statusNorm != "all" {
		rows, err = db.db.QueryContext(ctx, `select raw_json from products
			where lower(status) = ?
			  and (lower(name) like ?
			   or lower(slug) like ?
			   or lower(status) like ?
			   or lower(plan_name) like ?
			   or lower(support_email) like ?
			   or lower(date_refunded) like ?)
			order by name`, statusNorm, like, like, like, like, like, like)
	} else {
		rows, err = db.db.QueryContext(ctx, `select raw_json from products
			where lower(name) like ?
			   or lower(slug) like ?
			   or lower(status) like ?
			   or lower(plan_name) like ?
			   or lower(support_email) like ?
			   or lower(date_refunded) like ?
			order by name`, like, like, like, like, like, like)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var products []appsumo.Product
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var product appsumo.Product
		if err := json.Unmarshal([]byte(raw), &product); err != nil {
			return nil, err
		}
		products = append(products, product)
	}
	return products, rows.Err()
}

func (db *DB) QueryReadOnly(ctx context.Context, query string) ([]map[string]string, error) {
	if err := validateReadOnlyQuery(query); err != nil {
		return nil, err
	}
	conn, err := db.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "pragma query_only = on"); err != nil {
		return nil, fmt.Errorf("enable read-only sqlite mode: %w", err)
	}
	out, queryErr := queryRows(ctx, conn, query)
	_, resetErr := conn.ExecContext(context.Background(), "pragma query_only = off")
	if queryErr != nil {
		return nil, queryErr
	}
	if resetErr != nil {
		return nil, fmt.Errorf("reset read-only sqlite mode: %w", resetErr)
	}
	return out, nil
}

func queryRows(ctx context.Context, conn *sql.Conn, query string) ([]map[string]string, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	columns, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		return nil, err
	}
	var out []map[string]string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		scan := make([]any, len(columns))
		for i := range values {
			scan[i] = &values[i]
		}
		if err := rows.Scan(scan...); err != nil {
			return nil, err
		}
		row := make(map[string]string, len(columns))
		for i, column := range columns {
			if values[i].Valid {
				row[column] = values[i].String
			} else {
				row[column] = ""
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, nil
}

// schemas are applied in order on every Open. Each is idempotent, so adding a
// table here is the whole migration.
var schemas = []string{
	`create table if not exists products (
		id integer,
		uuid text primary key,
		invoice_uuid text,
		name text not null,
		slug text,
		status text,
		plan_name text,
		support_email text,
		purchase_date text,
		redeem_date text,
		is_refunded integer not null default 0,
		date_refunded text not null default '',
		raw_json text not null,
		updated_at text not null
	)`,
	`create table if not exists sync_meta (
		key text primary key,
		last_synced_at text not null,
		synced_count integer not null default 0,
		declared_total integer not null default 0,
		filters text not null default '',
		includes_refunded integer not null default 0
	)`,
	dealsSchema,
	threadsSchema,
	watchSchema,
}

func (db *DB) init(ctx context.Context) error {
	for index, schema := range schemas {
		if _, err := db.db.ExecContext(ctx, schema); err != nil {
			return fmt.Errorf("apply schema %d: %w", index, err)
		}
	}
	// Migrate existing products table to add refund columns if they do not exist.
	_, _ = db.db.ExecContext(ctx, "alter table products add column is_refunded integer not null default 0")
	_, _ = db.db.ExecContext(ctx, "alter table products add column date_refunded text not null default ''")
	// Migrate existing deals table to add new columns if they do not exist
	for _, col := range []string{"card_description", "value_prop", "best_for", "alternative_to", "integrations", "subcategory"} {
		_, _ = db.db.ExecContext(ctx, fmt.Sprintf("alter table deals add column %s text", col))
	}
	return nil
}

func validateReadOnlyQuery(query string) error {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return fmt.Errorf("query is empty")
	}
	lower := strings.ToLower(trimmed)
	for _, blocked := range []string{"insert ", "update ", "delete ", "drop ", "alter ", "create ", "replace ", "pragma ", "attach ", "detach ", "vacuum "} {
		if strings.Contains(lower, blocked) || strings.HasPrefix(lower, strings.TrimSpace(blocked)) {
			return fmt.Errorf("only read-only select queries are allowed")
		}
	}
	// Match the first token rather than the literal "select ", so a query
	// formatted across lines is not rejected for having a newline where the
	// check expected a space.
	if fields := strings.Fields(lower); len(fields) == 0 || fields[0] != "select" {
		return fmt.Errorf("only select queries are allowed")
	}
	withoutFinalSemicolon := strings.TrimSuffix(lower, ";")
	if strings.Contains(withoutFinalSemicolon, ";") {
		return fmt.Errorf("multiple SQL statements are not allowed")
	}
	return nil
}

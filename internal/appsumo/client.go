package appsumo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://appsumo.com"
const maxResponseBodyBytes = 10 << 20

type ClientOptions struct {
	BaseURL    string
	Cookie     string
	HTTPClient *http.Client
}

type Client struct {
	baseURL string
	cookie  string
	http    *http.Client
}

func defaultHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   25 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   45 * time.Second,
	}
}

func NewClient(options ClientOptions) *Client {
	baseURL := strings.TrimRight(options.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	httpClient := options.HTTPClient
	if httpClient == nil {
		httpClient = defaultHTTPClient()
	}
	return &Client{
		baseURL: baseURL,
		cookie:  strings.TrimSpace(options.Cookie),
		http:    httpClient,
	}
}

func (c *Client) AuthStatus(ctx context.Context) (*AuthStatus, error) {
	var raw struct {
		User struct {
			IsAuthenticated bool   `json:"is_authenticated"`
			Email           string `json:"email"`
			CustomerID      string `json:"customer_id"`
		} `json:"user"`
	}
	if err := c.getJSON(ctx, "/api/sessions/current/", nil, &raw); err != nil {
		return nil, c.withAccountAuthHint(err)
	}
	return &AuthStatus{
		HasCookie:     c.cookie != "",
		Authenticated: raw.User.IsAuthenticated,
	}, nil
}

func (c *Client) FetchProductsPage(ctx context.Context, page int) (*ProductsPage, error) {
	return c.FetchProductsPageWithFilter(ctx, page, "")
}

func (c *Client) FetchProductsPageWithFilter(ctx context.Context, page int, filter string) (*ProductsPage, error) {
	if page < 1 {
		page = 1
	}
	query := map[string]string{"page": fmt.Sprintf("%d", page)}
	trimmedFilter := strings.ToLower(strings.TrimSpace(filter))
	if trimmedFilter != "" && trimmedFilter != ProductFilterAll {
		query["f"] = trimmedFilter
	}
	var envelope ProductsEnvelope
	if err := c.getJSON(ctx, "/api/v2/account/products/", query, &envelope); err != nil {
		return nil, c.withAccountAuthHint(err)
	}
	return &envelope.Products, nil
}

// FetchAllProducts collects every buyer product across all lifecycle filter
// buckets (active, outdated, refunded) and deduplicates by product UUID.
//
// Measured live 2026-11-27: omitting `f` (or sending `f=all`) returns only the
// `active` bucket and silently excludes `outdated` and `refunded` products. If
// a server ignores `f` (for example a single-bucket test fixture or a future
// unified endpoint), subsequent buckets yield zero new UUIDs on page 1 and stop
// without inflating the declared total.
func (c *Client) FetchAllProducts(ctx context.Context) ([]Product, int, error) {
	var all []Product
	seen := make(map[string]struct{})
	total := 0

	for bucketIndex, filter := range FullAccountProductFilters {
		bucketItems, bucketCount, ignoredFilter, err := c.fetchFilterBucket(ctx, filter, seen, bucketIndex > 0)
		if err != nil {
			return nil, 0, err
		}
		if ignoredFilter {
			continue
		}
		all = append(all, bucketItems...)
		if len(bucketItems) > 0 || bucketCount == 0 {
			// When a bucket overlaps partially with previously seen rows, use
			// the count of newly discovered unique items rather than inflating
			// the declared total with duplicates.
			if bucketIndex == 0 || bucketCount == len(bucketItems) {
				total += bucketCount
			} else {
				total += len(bucketItems)
			}
		}
	}
	return all, total, nil
}

// FetchProductsByFilter fetches either all lifecycle buckets ("all" or "") or
// one specific AppSumo account filter ("active", "not-redeemed", "outdated",
// "refunded").
func (c *Client) FetchProductsByFilter(ctx context.Context, filter string) ([]Product, int, error) {
	normalized, err := ValidateProductFilter(filter)
	if err != nil {
		return nil, 0, err
	}
	if normalized == ProductFilterAll {
		return c.FetchAllProducts(ctx)
	}
	seen := make(map[string]struct{})
	items, count, _, err := c.fetchFilterBucket(ctx, normalized, seen, false)
	if err != nil {
		return nil, 0, err
	}
	return items, count, nil
}

func (c *Client) fetchFilterBucket(ctx context.Context, filter string, seen map[string]struct{}, stopIfPageOneAllSeen bool) ([]Product, int, bool, error) {
	var bucket []Product
	declaredTotal := 0

	for pageNum := 1; pageNum <= 200; pageNum++ {
		page, err := c.FetchProductsPageWithFilter(ctx, pageNum, filter)
		if err != nil {
			return nil, 0, false, err
		}
		if pageNum == 1 {
			declaredTotal = page.Count
		}
		added := 0
		for _, item := range page.Results {
			key := item.DedupKey()
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			bucket = append(bucket, item)
			added++
		}
		if pageNum == 1 && stopIfPageOneAllSeen && len(page.Results) > 0 && added == 0 {
			return nil, 0, true, nil
		}
		if page.Next == nil || strings.TrimSpace(*page.Next) == "" {
			return bucket, declaredTotal, false, nil
		}
		if len(page.Results) == 0 || added == 0 {
			return bucket, declaredTotal, false, nil
		}
	}
	return nil, 0, false, fmt.Errorf("pagination exceeded safety cap for filter %q", filter)
}

func (c *Client) FetchProductsCSV(ctx context.Context) ([]byte, error) {
	return c.FetchProductsCSVWithFilter(ctx, "")
}

func (c *Client) FetchProductsCSVWithFilter(ctx context.Context, filter string) ([]byte, error) {
	normalized, err := ValidateProductFilter(filter)
	if err != nil {
		return nil, err
	}
	var query map[string]string
	if normalized != ProductFilterAll {
		query = map[string]string{"f": normalized}
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v2/account/products/download/", query)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, readErr := readBody(resp.Body, maxResponseBodyBytes)
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.withAccountAuthHint(fmt.Errorf("GET %s returned HTTP %d", req.URL.Path, resp.StatusCode))
	}
	return body, nil
}

// getHTML reads a rendered page body. Public product pages embed their data as
// a __NEXT_DATA__ island, which is the only published source for a slug's deal id.
// HTTPStatusError reports a non-2xx HTTP status from AppSumo.
type HTTPStatusError struct {
	Method     string
	Path       string
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("%s %s returned HTTP %d", e.Method, e.Path, e.StatusCode)
}

func (c *Client) getHTML(ctx context.Context, path string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		req, err := c.newRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := readBody(resp.Body, maxResponseBodyBytes)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, &HTTPStatusError{Method: http.MethodGet, Path: req.URL.Path, StatusCode: resp.StatusCode}
		}
		return body, nil
	}
	return nil, lastErr
}

func (c *Client) getJSON(ctx context.Context, path string, query map[string]string, target any) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		req, err := c.newRequest(ctx, http.MethodGet, path, query)
		if err != nil {
			return err
		}
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := readBody(resp.Body, maxResponseBodyBytes)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("GET %s returned HTTP %d", req.URL.Path, resp.StatusCode)
		}
		contentType := resp.Header.Get("Content-Type")
		if !strings.Contains(strings.ToLower(contentType), "application/json") {
			return fmt.Errorf("GET %s returned %s instead of json", req.URL.Path, describeContentType(contentType))
		}
		if err := json.Unmarshal(body, target); err != nil {
			return fmt.Errorf("decode %s: %w", req.URL.Path, err)
		}
		return nil
	}
	return lastErr
}

func (c *Client) newRequest(ctx context.Context, method, path string, query map[string]string) (*http.Request, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, err
	}
	rel, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	full := base.ResolveReference(rel)
	values := full.Query()
	for key, value := range query {
		values.Set(key, value)
	}
	full.RawQuery = values.Encode()

	req, err := http.NewRequestWithContext(ctx, method, full.String(), nil)
	if err != nil {
		return nil, err
	}
	if c.cookie != "" && shouldSendCookie(full) {
		req.Header.Set("Cookie", c.cookie)
	}
	req.Header.Set("Accept", "application/json, text/csv;q=0.9, */*;q=0.1")
	req.Header.Set("User-Agent", "appsumo-cli/0.1")
	return req, nil
}

// describeContentType names what came back without echoing a whole HTML page
// into an error string.
func describeContentType(contentType string) string {
	contentType = strings.TrimSpace(strings.Split(contentType, ";")[0])
	if contentType == "" {
		return "an untyped response"
	}
	return contentType
}

// accountAuthHint explains how to supply a session for the account surface, and
// is attached only by the commands that actually need one.
//
// It names the two sources rt.cookie() reads, in that order. Read this as the
// user does: they ran a command, it failed, and this line is the only place the
// next step can come from.
func (c *Client) accountAuthHint() string {
	if c.cookie == "" {
		return "no AppSumo session cookie is configured; set APPSUMO_COOKIE " +
			"or pass --cookie-file <path> pointing at a file containing a full Cookie header"
	}
	return "the configured AppSumo session cookie was not accepted; it has probably expired, " +
		"so refresh it from a logged-in browser session"
}

// withAccountAuthHint wraps an account-endpoint failure with the remedy. Public
// surfaces must never call it.
func (c *Client) withAccountAuthHint(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w\n%s", err, c.accountAuthHint())
}

func shouldSendCookie(target *url.URL) bool {
	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return target.Scheme == "https" && host == "appsumo.com"
}

func readBody(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeded %d byte limit", limit)
	}
	return data, nil
}

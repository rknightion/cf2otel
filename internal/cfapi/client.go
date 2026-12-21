package cfapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rknightion/cf2otel/internal/config"
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Observer receives one event per HTTP attempt. Implementations must use bounded labels.
type Observer func(method, route string, status int, duration time.Duration, retry bool)

// HTTPError retains only the response status and numeric Cloudflare error code.
// Response messages may contain private request data and are never included.
type HTTPError struct{ Status, Code int }

func (e *HTTPError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("cloudflare HTTP %d: code %d", e.Status, e.Code)
	}
	return fmt.Sprintf("cloudflare HTTP %d: request failed", e.Status)
}

// ResponseTooLargeError reports a response body past the client's size cap.
// Callers that can live without one body detect it with errors.As.
type ResponseTooLargeError struct{ Cap int64 }

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("cloudflare response exceeds %d bytes", e.Cap)
}

type HTTPClient struct {
	base               string
	token              string
	client             *http.Client
	cap                int64
	observer           Observer
	requestObserver    RequestObserver
	mu                 sync.Mutex
	settings           map[string]cachedSettings
	now                func() time.Time
	entitlementBackoff time.Duration
	settingsPending    map[string]chan struct{}
}
type cachedSettings struct {
	value   DatasetSettings
	expires time.Time
}

func New(cfg config.CloudflareConfig) *HTTPClient { return NewObserved(cfg, nil) }
func NewObserved(cfg config.CloudflareConfig, obs Observer) *HTTPClient {
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.cloudflare.com/client/v4"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = 16 << 20
	}
	return &HTTPClient{base: strings.TrimRight(cfg.APIBase, "/"), token: cfg.APIToken.Value(), client: &http.Client{Timeout: cfg.Timeout, Transport: observedTransport{next: newTransport(), observer: obs}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, cap: cfg.MaxResponseBytes, observer: obs, settings: make(map[string]cachedSettings), entitlementBackoff: cfg.EntitlementBackoff}
}

func newTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t := base.Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 10 * time.Second, PingTimeout: 5 * time.Second}
	return t
}

func (c *HTTPClient) do(ctx context.Context, method, path string, query url.Values, body []byte) ([]byte, error) {
	// Guard before URL processing or any I/O.
	if method != http.MethodGet && (method != http.MethodPost || path != "/graphql") {
		return nil, fmt.Errorf("cloudflare client refuses %s %s", method, path)
	}
	if !validPath(path) {
		return nil, errors.New("invalid API path")
	}
	u, err := url.Parse(c.base + path)
	if err != nil {
		return nil, err
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	for attempt := 0; attempt < 5; attempt++ {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method == http.MethodPost && scopeBudgets.enabled() {
			req.Header.Set("X-Rate-Limit-Type", "account-based")
		}
		resp, err := c.doRedirects(req)
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		retry := err == nil && (status == 429 || status == 502 || status == 503 || status == 504)
		if err != nil {
			return nil, err
		}
		limited := io.LimitReader(resp.Body, c.cap+1)
		raw, readErr := io.ReadAll(limited)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if int64(len(raw)) > c.cap {
			return nil, &ResponseTooLargeError{Cap: c.cap}
		}
		if retry && attempt < 4 {
			delay := time.Duration(1<<attempt) * 100 * time.Millisecond
			if parsed, ok := retryAfterDelay(resp.Header.Get("Retry-After"), time.Now()); ok {
				delay = parsed
				if method == http.MethodGet {
					delay = restBudget.restPause(delay)
				}
			}
			if delay < 0 {
				delay = 0
			}
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		if status < 200 || status >= 300 {
			return nil, &HTTPError{Status: status, Code: errorCode(raw)}
		}
		return raw, nil
	}
	return nil, errors.New("cloudflare retries exhausted")
}

// validPath reports whether every segment of an already escaped API path names
// exactly one resource. url.PathEscape leaves dot segments as they are, and
// query values are passed separately, so both are checked here for all callers.
// An escaped slash inside an opaque ID is allowed unless it forms a dot segment.
func validPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/")
	if !ok || strings.ContainsAny(path, "?#") {
		return false
	}
	for _, segment := range strings.Split(rest, "/") {
		value, err := url.PathUnescape(segment)
		if err != nil || value == "" || strings.Contains(value, `\`) {
			return false
		}
		for part := range strings.SplitSeq(value, "/") {
			if part == "." || part == ".." {
				return false
			}
		}
	}
	return true
}

// Each redirect is a separate timed HTTP exchange. Keeping the standard client
// timeout on every hop bounds headers and body reads, while quota waits happen
// before Do starts that timer. The original caller context bounds the whole chain.
func (c *HTTPClient) doRedirects(req *http.Request) (*http.Response, error) {
	budget := restBudget
	var resource *tokenBucket
	if req.Method == http.MethodPost {
		budget = graphqlBudget
		resource = scopeBudgets.bucket(quotaScope(req.Context()))
	}
	for hops := 0; ; hops++ {
		waiting := time.Now()
		if err := acquireBudgets(req.Context(), resource, budget, totalBudget); err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, err
		}
		started := time.Now()
		wait := started.Sub(waiting)
		resp, err := c.client.Do(req)
		if resp != nil && budget == restBudget {
			budget.observeRESTHeaders(resp.Header)
		}
		statusCode := 0
		if resp != nil {
			statusCode = resp.StatusCode
		}
		observePollRequest(req.Context(), time.Since(started), wait, requestErrorClass(statusCode, err) != "")
		if c.requestObserver != nil {
			status := 0
			if resp != nil {
				status = resp.StatusCode
			}
			method := "rest"
			if req.Method == http.MethodPost {
				method = "graphql"
			}
			c.requestObserver(req.Context(), RequestObservation{
				Method: method, Status: status, Started: started,
				Duration: time.Since(started), LimiterWait: wait,
				ErrorClass: requestErrorClass(status, err),
			})
		}
		if err != nil {
			return resp, err
		}
		method := req.Method
		replay := true
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
			replay = false
		case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		default:
			return resp, nil
		}
		// GraphQL POST is read-only only at its original endpoint. Neither
		// converting it to GET nor replaying it elsewhere preserves that
		// contract. Let the public caller report the original HTTP status.
		if method != http.MethodGet && method != http.MethodHead {
			return resp, nil
		}
		location := resp.Header.Get("Location")
		if location == "" {
			return resp, nil
		}
		// Bound draining even for a hostile redirect response, and release the
		// per-hop timeout before waiting for the next quota token.
		_, _ = io.CopyN(io.Discard, resp.Body, 2048)
		_ = resp.Body.Close()
		if hops >= 9 {
			return nil, errors.New("cloudflare stopped after 10 redirects")
		}
		nextURL, err := req.URL.Parse(location)
		if err != nil {
			return nil, err
		}
		var body io.ReadCloser
		if replay && req.GetBody != nil {
			body, err = req.GetBody()
			if err != nil {
				return nil, err
			}
		}
		next, err := http.NewRequestWithContext(req.Context(), method, nextURL.String(), body)
		if err != nil {
			if body != nil {
				_ = body.Close()
			}
			return nil, err
		}
		next.Header = req.Header.Clone()
		// Never forward credentials to a different origin, including a downgrade.
		if req.URL.Scheme != nextURL.Scheme || req.URL.Host != nextURL.Host {
			next.Header.Del("Authorization")
			next.Header.Del("Cookie")
		}
		if replay {
			next.GetBody, next.ContentLength = req.GetBody, req.ContentLength
		} else {
			next.Header.Del("Content-Type")
			next.Header.Del("Content-Length")
		}
		req = next
	}
}

func safeError(raw []byte) string {
	if code := errorCode(raw); code != 0 {
		return fmt.Sprintf("code %d", code)
	}
	return "request failed"
}
func errorCode(raw []byte) int {
	var v struct {
		Errors []struct {
			Code int `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &v) == nil && len(v.Errors) > 0 {
		return v.Errors[0].Code
	}
	return 0
}
func (c *HTTPClient) Get(ctx context.Context, path string, query url.Values, out any) error {
	raw, err := c.do(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	var env struct {
		Success *bool           `json:"success"`
		Errors  json.RawMessage `json:"errors"`
		Result  json.RawMessage `json:"result"`
	}
	if err = json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.Success != nil && !*env.Success {
		return fmt.Errorf("cloudflare API: %s", safeError(raw))
	}
	if len(env.Result) == 0 {
		return errors.New("cloudflare result missing")
	}
	return json.Unmarshal(env.Result, out)
}
func (c *HTTPClient) GetRaw(ctx context.Context, path string, query url.Values, out any) error {
	raw, err := c.do(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	// RawMessage callers inspect body endpoints that need not return JSON.
	// Keep typed destinations' existing JSON decoding contract.
	if body, ok := out.(*json.RawMessage); ok && body != nil {
		*body = append((*body)[:0], raw...)
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (c *HTTPClient) GetPage(ctx context.Context, path string, query url.Values, out any) error {
	raw, err := c.do(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	var env struct {
		Success *bool           `json:"success"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.Success != nil && !*env.Success {
		return fmt.Errorf("cloudflare API: %s", safeError(raw))
	}
	if len(env.Result) == 0 {
		return errors.New("cloudflare result missing")
	}
	return json.Unmarshal(raw, out)
}
func (c *HTTPClient) Accounts(ctx context.Context) ([]Account, error) {
	var a []Account
	err := c.Pages(ctx, "/accounts", nil, 100, &a)
	return a, err
}
func (c *HTTPClient) Zones(ctx context.Context) ([]Zone, error) {
	var z []Zone
	err := c.Pages(ctx, "/zones", nil, 100, &z)
	return z, err
}
func (c *HTTPClient) Gateways(ctx context.Context, accountID string) ([]Gateway, error) {
	var g []Gateway
	err := c.Pages(ctx, "/accounts/"+url.PathEscape(accountID)+"/ai-gateway/gateways", nil, 100, &g)
	return g, err
}

// Pages follows page/per_page until a short or empty page; total_count is unreliable.
func (c *HTTPClient) Pages(ctx context.Context, path string, query url.Values, perPage int, out any) error {
	if perPage <= 0 {
		perPage = 100
	}
	rows := make([]json.RawMessage, 0)
	for page := 1; page <= 10000; page++ {
		q := cloneValues(query)
		q.Set("page", strconv.Itoa(page))
		q.Set("per_page", strconv.Itoa(perPage))
		raw, err := c.do(ctx, http.MethodGet, path, q, nil)
		if err != nil {
			return err
		}
		var env Page
		if err = json.Unmarshal(raw, &env); err != nil {
			return err
		}
		var chunk []json.RawMessage
		if err = json.Unmarshal(env.Result, &chunk); err != nil {
			return err
		}
		rows = append(rows, chunk...)
		actualPageSize := perPage
		if env.ResultInfo.PerPage > 0 {
			actualPageSize = env.ResultInfo.PerPage
		}
		if len(chunk) < actualPageSize {
			break
		}
		if page == 10000 {
			return errors.New("cloudflare pagination limit reached")
		}
	}
	b, _ := json.Marshal(rows)
	return json.Unmarshal(b, out)
}

// Cursors follows result_info.cursor and rejects repeated cursors.
func (c *HTTPClient) Cursors(ctx context.Context, path string, query url.Values, out any) error {
	rows := make([]json.RawMessage, 0)
	seen := map[string]bool{}
	cursor := ""
	for i := 0; i < 10000; i++ {
		q := cloneValues(query)
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		raw, err := c.do(ctx, http.MethodGet, path, q, nil)
		if err != nil {
			return err
		}
		var env Page
		if err = json.Unmarshal(raw, &env); err != nil {
			return err
		}
		var chunk []json.RawMessage
		if err = json.Unmarshal(env.Result, &chunk); err != nil {
			return err
		}
		rows = append(rows, chunk...)
		cursor = env.ResultInfo.Cursor
		if cursor == "" {
			b, _ := json.Marshal(rows)
			return json.Unmarshal(b, out)
		}
		if seen[cursor] {
			return errors.New("cloudflare cursor repeated")
		}
		seen[cursor] = true
	}
	return errors.New("cloudflare cursor pagination limit reached")
}
func cloneValues(v url.Values) url.Values {
	q := url.Values{}
	for k, values := range v {
		q[k] = append([]string(nil), values...)
	}
	return q
}

// observedTransport records each attempt, including retries, at a bounded route.
type observedTransport struct {
	next     http.RoundTripper
	observer Observer
}

func (t observedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	started := time.Now()
	resp, err := t.next.RoundTrip(r)
	if t.observer != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		retry := status == 429 || status == 502 || status == 503 || status == 504
		t.observer(r.Method, routeName(r.URL.Path), status, time.Since(started), retry)
	}
	return resp, err
}
func routeName(path string) string {
	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		switch parts[i-1] {
		case "accounts":
			if parts[i] != "" {
				parts[i] = "{account_id}"
			}
		case "zones":
			if parts[i] != "" {
				parts[i] = "{zone_id}"
			}
		case "gateways":
			if parts[i] != "" {
				parts[i] = "{gateway_id}"
			}
		case "logs":
			if parts[i] != "" {
				parts[i] = "{log_id}"
			}
		}
	}
	return strings.Join(parts, "/")
}

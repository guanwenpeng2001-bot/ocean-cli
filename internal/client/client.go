package client

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guanwenpeng2001-bot/ocean-cli/internal/config"
)

const (
	AuthorizeBaseURL = "https://open.oceanengine.com/audit/oauth.html"
	DefaultTimeout   = 30 * time.Second
)

type Client struct {
	HTTP         *http.Client
	BaseURL      string
	AccessToken  string
	RateLimitQPS float64

	mu         sync.Mutex
	lastReqAt  time.Time
}

type APIResponse struct {
	Code       int             `json:"code"`
	Message    string          `json:"message"`
	RequestID  string          `json:"request_id"`
	Data       any             `json:"data"`
	HTTPStatus int             `json:"-"`
	RawBody    []byte          `json:"-"`
}

type PartialResult struct {
	HasPartialErrors bool  `json:"has_partial_errors"`
	Succeeded        []any `json:"succeeded,omitempty"`
	Failed           []any `json:"failed,omitempty"`
}

type TokenPayload struct {
	AccessToken           string `json:"access_token"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshToken          string `json:"refresh_token"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
	AdvertiserID          int64  `json:"advertiser_id,omitempty"`
	AdvertiserIDs         []int64 `json:"advertiser_ids,omitempty"`
}

func New(baseURL, accessToken string, qps float64) *Client {
	if baseURL == "" {
		baseURL = config.DefaultBaseURL
	}
	if qps <= 0 {
		qps = 8
	}
	return &Client{
		HTTP:         &http.Client{Timeout: DefaultTimeout},
		BaseURL:      strings.TrimRight(baseURL, "/"),
		AccessToken:  accessToken,
		RateLimitQPS: qps,
	}
}

func NormalizeAPIPath(p string) string {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !strings.HasPrefix(p, "/open_api/") {
		p = "/open_api" + p
	}
	if !strings.HasSuffix(p, "/") {
		p = p + "/"
	}
	return p
}

func BuildAuthorizeURL(appID int64, state, redirectURI string) string {
	u, _ := url.Parse(AuthorizeBaseURL)
	q := u.Query()
	q.Set("app_id", strconv.FormatInt(appID, 10))
	if state != "" {
		q.Set("state", state)
	}
	if redirectURI != "" {
		q.Set("redirect_uri", redirectURI)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (c *Client) throttle(ctx context.Context) error {
	if c.RateLimitQPS <= 0 {
		return nil
	}
	minGap := time.Duration(float64(time.Second) / c.RateLimitQPS)
	c.mu.Lock()
	wait := time.Until(c.lastReqAt.Add(minGap))
	if wait > 0 {
		c.lastReqAt = c.lastReqAt.Add(minGap)
	} else {
		c.lastReqAt = time.Now()
	}
	c.mu.Unlock()

	if wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil
}

// DoJSON executes a JSON GET/POST request against Ocean Engine Open API.
// Read-only GET requests automatically retry transient rate-limit/5xx errors; mutating POSTs NEVER auto-retry.
func (c *Client) DoJSON(ctx context.Context, method, apiPath string, query map[string]any, body any) (*APIResponse, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	normPath := NormalizeAPIPath(apiPath)
	fullURL := c.BaseURL + normPath

	if len(query) > 0 {
		q := url.Values{}
		for k, v := range query {
			q.Set(k, encodeQueryValue(v))
		}
		fullURL += "?" + q.Encode()
	}

	var bodyBytes []byte
	if body != nil && method != http.MethodGet {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyBytes = b
	}

	maxAttempts := 1
	if method == http.MethodGet {
		maxAttempts = 4
	}

	var lastResp *APIResponse
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := c.throttle(ctx); err != nil {
			return nil, err
		}

		var reader io.Reader
		if len(bodyBytes) > 0 {
			reader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
		if err != nil {
			return nil, err
		}
		if c.AccessToken != "" {
			req.Header.Set("Access-Token", c.AccessToken)
		}
		if len(bodyBytes) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", "ocean-cli/0.1")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			if attempt < maxAttempts {
				sleepBackoff(ctx, attempt)
				continue
			}
			return nil, fmt.Errorf("http %s %s failed: %w", method, normPath, err)
		}

		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read response body: %w", readErr)
		}

		parsed := &APIResponse{
			HTTPStatus: resp.StatusCode,
			RawBody:    raw,
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		_ = dec.Decode(parsed)

		lastResp = parsed
		// Retry GET on transient HTTP 429/5xx or Ocean Engine QPS codes 40100/40110/50000
		if method == http.MethodGet && attempt < maxAttempts && isRetryable(resp.StatusCode, parsed.Code) {
			sleepBackoff(ctx, attempt)
			continue
		}
		return parsed, nil
	}

	if lastResp != nil {
		return lastResp, nil
	}
	return nil, lastErr
}

// UploadMultipart sends multipart/form-data (used by file/video/ad and file/image/ad).
func (c *Client) UploadMultipart(ctx context.Context, apiPath string, fields map[string]string, fileField, filePath string) (*APIResponse, error) {
	if err := c.throttle(ctx); err != nil {
		return nil, err
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open upload file %s: %w", filePath, err)
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	if fileField != "" {
		part, err := mw.CreateFormFile(fileField, filepath.Base(filePath))
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(part, f); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	normPath := NormalizeAPIPath(apiPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+normPath, &buf)
	if err != nil {
		return nil, err
	}
	if c.AccessToken != "" {
		req.Header.Set("Access-Token", c.AccessToken)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("User-Agent", "ocean-cli/0.1")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	parsed := &APIResponse{HTTPStatus: resp.StatusCode, RawBody: raw}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(parsed)
	return parsed, nil
}

// FileMD5 computes lowercase hex MD5 required by Ocean Engine file/video/ad (video_signature) & file/image/ad (image_signature).
func FileMD5(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// ExchangeAuthCode exchanges an OAuth2 auth_code for access_token + refresh_token.
func ExchangeAuthCode(ctx context.Context, baseURL string, appID int64, secret, authCode string) (*TokenPayload, *APIResponse, error) {
	c := New(baseURL, "", 8)
	resp, err := c.DoJSON(ctx, http.MethodPost, "/open_api/oauth2/access_token/", nil, map[string]any{
		"app_id":    appID,
		"secret":    secret,
		"auth_code": authCode,
	})
	if err != nil {
		return nil, nil, err
	}
	if resp.Code != 0 {
		return nil, resp, fmt.Errorf("ocean oauth2 error %d: %s (request_id=%s)", resp.Code, resp.Message, resp.RequestID)
	}
	tok, err := decodeTokenPayload(resp.Data)
	return tok, resp, err
}

// RefreshTokenLocked safely refreshes the single-use Ocean Engine refresh_token under a cross-process
// file lock (~/.ocean-cli/locks/refresh_<profile>.lock). If another process already refreshed while we waited,
// returns the fresh token without consuming the new refresh_token.
func RefreshTokenLocked(ctx context.Context, profileName string, force bool) (*TokenPayload, string, error) {
	lock, err := config.AcquireLock("refresh_"+sanitizeLockName(profileName), 30*time.Second)
	if err != nil {
		return nil, "", err
	}
	defer lock.Release()

	// Re-read config inside lock to detect concurrent refresh!
	cfg, err := config.Load()
	if err != nil {
		return nil, "", err
	}
	prof, idx, err := cfg.ResolveProfile(profileName)
	if err != nil {
		return nil, "", err
	}
	if !force && !prof.TokenExpiringSoon(10*time.Minute) {
		existing, err := config.GetSecret(prof.AccessToken)
		if err == nil && existing != "" {
			return &TokenPayload{AccessToken: existing}, "", nil
		}
	}

	secret, err := config.GetSecret(prof.AppSecret)
	if err != nil {
		return nil, "", fmt.Errorf("load app_secret: %w", err)
	}
	refreshTok, err := config.GetSecret(prof.RefreshToken)
	if err != nil {
		return nil, "", fmt.Errorf("load refresh_token: %w", err)
	}

	c := New(prof.EffectiveBaseURL(), "", prof.Guardrails.RateLimitQPS)
	resp, err := c.DoJSON(ctx, http.MethodPost, "/open_api/oauth2/refresh_token/", nil, map[string]any{
		"app_id":        prof.AppID,
		"secret":        secret,
		"refresh_token": refreshTok,
	})
	if err != nil {
		return nil, "", err
	}
	if resp.Code != 0 {
		return nil, resp.RequestID, fmt.Errorf("refresh_token failed (code=%d): %s (request_id=%s)", resp.Code, resp.Message, resp.RequestID)
	}
	tok, err := decodeTokenPayload(resp.Data)
	if err != nil {
		return nil, resp.RequestID, err
	}

	if err := config.SetSecret(prof.AccessToken.ID, tok.AccessToken); err != nil {
		return nil, resp.RequestID, err
	}
	if tok.RefreshToken != "" {
		if err := config.SetSecret(prof.RefreshToken.ID, tok.RefreshToken); err != nil {
			return nil, resp.RequestID, err
		}
	}
	now := time.Now()
	if tok.ExpiresIn > 0 {
		cfg.Profiles[idx].AccessTokenExpiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	if tok.RefreshTokenExpiresIn > 0 {
		cfg.Profiles[idx].RefreshTokenExpiresAt = now.Add(time.Duration(tok.RefreshTokenExpiresIn) * time.Second).Format(time.RFC3339)
	}
	cfg.Profiles[idx].UpdatedAt = now.Format(time.RFC3339)
	if err := config.Save(cfg); err != nil {
		return nil, resp.RequestID, err
	}
	return tok, resp.RequestID, nil
}

// ExtractPartialFailures inspects an Ocean Engine code=0 response for embedded partial batch failures
// (e.g. data.errors[], data.error_list[], data.fail_list[]).
func ExtractPartialFailures(data any) PartialResult {
	m, ok := data.(map[string]any)
	if !ok {
		return PartialResult{}
	}
	var failed []any
	for _, fk := range []string{"errors", "error_list", "fail_list", "fail_ids"} {
		if arr, ok := m[fk].([]any); ok && len(arr) > 0 {
			failed = append(failed, arr...)
		}
	}
	if len(failed) == 0 {
		return PartialResult{}
	}
	var succeeded []any
	for _, sk := range []string{"project_ids", "promotion_ids", "success_list", "material_ids", "comment_ids"} {
		if arr, ok := m[sk].([]any); ok && len(arr) > 0 {
			succeeded = append(succeeded, arr...)
		}
	}
	return PartialResult{
		HasPartialErrors: true,
		Succeeded:        succeeded,
		Failed:           failed,
	}
}

// FetchAllPages fetches paginated GET endpoints up to pageLimit pages with optional delay.
func (c *Client) FetchAllPages(ctx context.Context, apiPath string, baseQuery map[string]any, pageLimit int, pageDelay time.Duration) (map[string]any, string, bool, error) {
	if pageLimit <= 0 {
		pageLimit = 50
	}
	var allItems []any
	var lastReqID string
	var lastPageInfo map[string]any
	truncated := false

	for page := 1; page <= pageLimit; page++ {
		q := map[string]any{}
		for k, v := range baseQuery {
			q[k] = v
		}
		q["page"] = page
		if _, ok := q["page_size"]; !ok {
			q["page_size"] = 100
		}

		resp, err := c.DoJSON(ctx, http.MethodGet, apiPath, q, nil)
		if err != nil {
			return nil, lastReqID, truncated, err
		}
		lastReqID = resp.RequestID
		if resp.Code != 0 {
			return nil, lastReqID, truncated, fmt.Errorf("ocean api error %d: %s (request_id=%s)", resp.Code, resp.Message, resp.RequestID)
		}
		dm, ok := resp.Data.(map[string]any)
		if !ok {
			return map[string]any{"list": allItems}, lastReqID, truncated, nil
		}
		if list, ok := dm["list"].([]any); ok {
			allItems = append(allItems, list...)
		}
		pi, hasPI := dm["page_info"].(map[string]any)
		if !hasPI {
			break
		}
		lastPageInfo = pi
		totalPage := toInt(pi["total_page"])
		if totalPage <= 0 || page >= totalPage {
			break
		}
		if page == pageLimit && page < totalPage {
			truncated = true
			break
		}
		if pageDelay > 0 {
			select {
			case <-ctx.Done():
				return nil, lastReqID, true, ctx.Err()
			case <-time.After(pageDelay):
			}
		}
	}

	return map[string]any{
		"list":      allItems,
		"page_info": lastPageInfo,
		"count":     len(allItems),
	}, lastReqID, truncated, nil
}

func decodeTokenPayload(data any) (*TokenPayload, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var tok TokenPayload
	if err := json.Unmarshal(b, &tok); err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, fmt.Errorf("ocean oauth2 response missing access_token")
	}
	return &tok, nil
}

func encodeQueryValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func isRetryable(httpStatus, oceanCode int) bool {
	if httpStatus == 429 || httpStatus >= 500 {
		return true
	}
	switch oceanCode {
	case 40100, 40110, 50000:
		return true
	}
	return false
}

func sleepBackoff(ctx context.Context, attempt int) {
	base := time.Duration(300*(1<<(attempt-1))) * time.Millisecond
	jitter := time.Duration(rand.Intn(150)) * time.Millisecond
	select {
	case <-ctx.Done():
	case <-time.After(base + jitter):
	}
}

func sanitizeLockName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func toInt(v any) int {
	switch t := v.(type) {
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	default:
		return 0
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	IndexYes     = "INDEXED"
	IndexNo      = "NOT_INDEXED"
	IndexUnknown = "UNKNOWN"
)

type indexConfig struct {
	GoogleKey    string
	GoogleCX     string
	YandexKey    string
	YandexFolder string
}

type indexLookup struct {
	Google string
	Yandex string
}

// indexChecker checks Google and Yandex indexing and caches the result per
// domain. Official search APIs are used when credentials are configured. The
// public search HTML pages are only a fallback because Google and Yandex
// frequently answer automated requests with a JS challenge or a captcha.
type indexChecker struct {
	client *http.Client
	sem    chan struct{}
	cfg    indexConfig

	yandexMu   sync.Mutex
	yandexNext time.Time

	mu    sync.Mutex
	cache map[string]*indexEntry
}

type indexEntry struct {
	done chan struct{}
	res  indexLookup
}

func newIndexChecker(timeout time.Duration, cfg indexConfig) *indexChecker {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	cfg.GoogleKey = strings.TrimSpace(cfg.GoogleKey)
	cfg.GoogleCX = strings.TrimSpace(cfg.GoogleCX)
	cfg.YandexKey = strings.TrimSpace(cfg.YandexKey)
	cfg.YandexFolder = strings.TrimSpace(cfg.YandexFolder)

	return &indexChecker{
		client: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		sem:   make(chan struct{}, 4),
		cfg:   cfg,
		cache: make(map[string]*indexEntry),
	}
}

func (c *indexChecker) googleAPIEnabled() bool {
	return c.cfg.GoogleKey != "" && c.cfg.GoogleCX != ""
}

func (c *indexChecker) yandexAPIEnabled() bool {
	return c.cfg.YandexKey != "" && c.cfg.YandexFolder != ""
}

func isIndexed(r Result) bool {
	return r.GoogleIndex == IndexYes || r.YandexIndex == IndexYes
}

// Check returns the indexing state of domain in Google and Yandex. Engine
// errors, captchas, and timeouts are reported as IndexUnknown, never as
// IndexNo.
func (c *indexChecker) Check(ctx context.Context, domain string) indexLookup {
	unknown := indexLookup{Google: IndexUnknown, Yandex: IndexUnknown}
	if c == nil {
		return unknown
	}

	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if domain == "" {
		return unknown
	}

	c.mu.Lock()
	if e, ok := c.cache[domain]; ok {
		c.mu.Unlock()
		select {
		case <-e.done:
			return e.res
		case <-ctx.Done():
			return unknown
		}
	}
	e := &indexEntry{done: make(chan struct{})}
	c.cache[domain] = e
	c.mu.Unlock()

	var google, yandex string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		google = c.checkGoogle(ctx, domain)
	}()
	go func() {
		defer wg.Done()
		yandex = c.checkYandex(ctx, domain)
	}()
	wg.Wait()

	e.res = indexLookup{Google: google, Yandex: yandex}
	close(e.done)
	return e.res
}

func (c *indexChecker) checkGoogle(ctx context.Context, domain string) string {
	if c.googleAPIEnabled() {
		return c.checkGoogleAPI(ctx, domain)
	}
	return c.checkGoogleHTML(ctx, domain)
}

func (c *indexChecker) checkYandex(ctx context.Context, domain string) string {
	if c.yandexAPIEnabled() {
		return c.checkYandexAPI(ctx, domain)
	}
	return c.checkYandexHTML(ctx, domain)
}

func (c *indexChecker) checkGoogleHTML(ctx context.Context, domain string) string {
	values := url.Values{}
	values.Set("q", "site:"+domain)
	values.Set("num", "1")
	values.Set("hl", "en")
	values.Set("gbv", "1")

	target := "https://www.google.com/search?" + values.Encode()
	status, finalURL, body, err := c.fetch(ctx, target, "en-US,en;q=0.9")
	if err != nil {
		return IndexUnknown
	}
	return parseGoogleIndex(domain, status, finalURL, body)
}

func (c *indexChecker) checkYandexHTML(ctx context.Context, domain string) string {
	values := url.Values{}
	values.Set("text", "site:"+domain)

	target := "https://yandex.ru/search/?" + values.Encode()
	status, finalURL, body, err := c.fetch(ctx, target, "ru-RU,ru;q=0.9,en;q=0.8")
	if err != nil {
		return IndexUnknown
	}
	return parseYandexIndex(domain, status, finalURL, body)
}

func (c *indexChecker) checkGoogleAPI(ctx context.Context, domain string) string {
	values := url.Values{}
	values.Set("key", c.cfg.GoogleKey)
	values.Set("cx", c.cfg.GoogleCX)
	values.Set("q", "site:"+domain)
	values.Set("num", "1")

	target := "https://www.googleapis.com/customsearch/v1?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return IndexUnknown
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "reality-scanner/2")

	status, _, body, err := c.do(req)
	if err != nil {
		return IndexUnknown
	}
	return parseGoogleAPIResponse(status, body)
}

func (c *indexChecker) checkYandexAPI(ctx context.Context, domain string) string {
	if err := c.waitYandex(ctx); err != nil {
		return IndexUnknown
	}

	payload := struct {
		Query struct {
			SearchType string `json:"searchType"`
			QueryText  string `json:"queryText"`
		} `json:"query"`
		FolderID       string `json:"folderId"`
		ResponseFormat string `json:"responseFormat"`
		L10N           string `json:"l10n"`
	}{}
	payload.Query.SearchType = "SEARCH_TYPE_RU"
	payload.Query.QueryText = "site:" + domain
	payload.FolderID = c.cfg.YandexFolder
	payload.ResponseFormat = "FORMAT_XML"
	payload.L10N = "LOCALIZATION_RU"

	data, err := json.Marshal(payload)
	if err != nil {
		return IndexUnknown
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://searchapi.api.cloud.yandex.net/v2/web/search", bytes.NewReader(data))
	if err != nil {
		return IndexUnknown
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "reality-scanner/2")
	req.Header.Set("Authorization", "Api-Key "+c.cfg.YandexKey)

	status, _, body, err := c.do(req)
	if err != nil {
		return IndexUnknown
	}
	return parseYandexAPIResponse(status, body)
}

// waitYandex keeps synchronous Yandex Search API requests at no more than one
// per second, matching the service quota.
func (c *indexChecker) waitYandex(ctx context.Context) error {
	c.yandexMu.Lock()
	now := time.Now()
	wait := time.Duration(0)
	if c.yandexNext.After(now) {
		wait = time.Until(c.yandexNext)
		c.yandexNext = c.yandexNext.Add(time.Second)
	} else {
		c.yandexNext = now.Add(time.Second)
	}
	c.yandexMu.Unlock()

	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *indexChecker) fetch(ctx context.Context, target, acceptLanguage string) (int, string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("User-Agent", chromeUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", acceptLanguage)
	return c.do(req)
}

func (c *indexChecker) do(req *http.Request) (int, string, []byte, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-req.Context().Done():
		return 0, "", nil, req.Context().Err()
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if err != nil {
		return resp.StatusCode, finalURL, body, err
	}
	return resp.StatusCode, finalURL, body, nil
}

func parseGoogleAPIResponse(status int, body []byte) string {
	if status != http.StatusOK {
		return IndexUnknown
	}
	var payload struct {
		SearchInformation struct {
			TotalResults string `json:"totalResults"`
		} `json:"searchInformation"`
		Items []json.RawMessage `json:"items"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Error != nil {
		return IndexUnknown
	}
	if len(payload.Items) > 0 {
		return IndexYes
	}
	if total := strings.TrimSpace(payload.SearchInformation.TotalResults); total != "" {
		if n, err := strconv.ParseInt(total, 10, 64); err == nil {
			if n > 0 {
				return IndexYes
			}
			return IndexNo
		}
	}
	return IndexUnknown
}

func parseYandexAPIResponse(status int, body []byte) string {
	if status != http.StatusOK {
		return IndexUnknown
	}
	var payload struct {
		RawData []byte `json:"rawData"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || len(payload.RawData) == 0 {
		return IndexUnknown
	}

	var doc struct {
		Response struct {
			Error *struct {
				Code string `xml:"code,attr"`
				Text string `xml:",chardata"`
			} `xml:"error"`
			Found   string `xml:"found"`
			Results *struct {
				Grouping []struct {
					Groups []struct{} `xml:"group"`
				} `xml:"grouping"`
			} `xml:"results"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal(payload.RawData, &doc); err != nil {
		return IndexUnknown
	}
	if doc.Response.Error != nil {
		text := strings.ToLower(doc.Response.Error.Text)
		if doc.Response.Error.Code == "15" ||
			strings.Contains(text, "nothing found") ||
			strings.Contains(text, "ничего не найдено") {
			return IndexNo
		}
		return IndexUnknown
	}
	if found := strings.TrimSpace(doc.Response.Found); found != "" {
		if n, err := strconv.Atoi(found); err == nil {
			if n > 0 {
				return IndexYes
			}
			return IndexNo
		}
	}
	if doc.Response.Results != nil {
		for _, grouping := range doc.Response.Results.Grouping {
			if len(grouping.Groups) > 0 {
				return IndexYes
			}
		}
	}
	return IndexUnknown
}

var resultHrefPattern = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)

// hasResultLink reports whether the page contains a link to domain or one of
// its subdomains. Google redirect links (/url?q=...) are unwrapped, and links
// to the search engine itself are ignored by the host check.
func hasResultLink(body []byte, domain string) bool {
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if domain == "" {
		return false
	}

	for _, match := range resultHrefPattern.FindAllSubmatch(body, -1) {
		if len(match) < 2 {
			continue
		}
		href := strings.TrimSpace(html.UnescapeString(string(match[1])))
		if href == "" || strings.HasPrefix(href, "#") {
			continue
		}
		href = unwrapSearchRedirect(href)
		if strings.HasPrefix(href, "//") {
			href = "https:" + href
		}
		u, err := url.Parse(href)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func unwrapSearchRedirect(href string) string {
	lower := strings.ToLower(href)
	if !strings.HasPrefix(lower, "/url?") && !strings.HasPrefix(lower, "/url/?") {
		return href
	}
	u, err := url.Parse("https://www.google.com" + href)
	if err != nil {
		return href
	}
	if q := u.Query().Get("q"); q != "" {
		return q
	}
	if q := u.Query().Get("url"); q != "" {
		return q
	}
	return href
}

func parseGoogleIndex(domain string, status int, finalURL string, body []byte) string {
	if status != http.StatusOK {
		return IndexUnknown
	}
	lowerURL := strings.ToLower(finalURL)
	if containsAny(lowerURL, "/sorry/", "consent.google", "showcaptcha", "captcha") {
		return IndexUnknown
	}
	// Google serves an "enablejs" challenge page to automated clients. It has
	// no result links and no explicit "no results" message, so it falls
	// through to IndexUnknown below.
	if hasResultLink(body, domain) {
		return IndexYes
	}

	text := strings.ToLower(string(body))
	if containsAny(text,
		"did not match any documents",
		"did not match any results",
		"no results found for",
		"не совпадает ни с одним из документов",
		"ничего не найдено",
	) {
		return IndexNo
	}
	return IndexUnknown
}

func parseYandexIndex(domain string, status int, finalURL string, body []byte) string {
	if status != http.StatusOK {
		return IndexUnknown
	}
	lowerURL := strings.ToLower(finalURL)
	if containsAny(lowerURL, "showcaptcha", "captcha") {
		return IndexUnknown
	}
	if hasResultLink(body, domain) {
		return IndexYes
	}

	text := strings.ToLower(string(body))
	if containsAny(text, "showcaptcha", "smartcaptcha", "recaptcha") {
		return IndexUnknown
	}
	if containsAny(text, "serp-item", "organic-title", "organic__title") {
		return IndexYes
	}
	if containsAny(text,
		"ничего не нашлось",
		"ничего не найдено",
		"не найдено ни одного",
		"did not match any",
		"no results found",
		"nothing found",
	) {
		return IndexNo
	}
	return IndexUnknown
}

func containsAny(text string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(text, sub) {
			return true
		}
	}
	return false
}

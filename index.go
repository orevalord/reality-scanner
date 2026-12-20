package main

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	IndexYes     = "INDEXED"
	IndexNo      = "NOT_INDEXED"
	IndexUnknown = "UNKNOWN"
)

type indexLookup struct {
	Google string
	Yandex string
}

// indexChecker queries Google and Yandex with a site: search and caches the
// result per domain. A small semaphore limits parallel search requests so a
// scan does not trigger captchas immediately.
type indexChecker struct {
	client *http.Client
	sem    chan struct{}

	mu    sync.Mutex
	cache map[string]*indexEntry
}

type indexEntry struct {
	done chan struct{}
	res  indexLookup
}

func newIndexChecker(timeout time.Duration) *indexChecker {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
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
		cache: make(map[string]*indexEntry),
	}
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

func (c *indexChecker) checkYandex(ctx context.Context, domain string) string {
	values := url.Values{}
	values.Set("text", "site:"+domain)

	target := "https://yandex.ru/search/?" + values.Encode()
	status, finalURL, body, err := c.fetch(ctx, target, "ru-RU,ru;q=0.9,en;q=0.8")
	if err != nil {
		return IndexUnknown
	}
	return parseYandexIndex(domain, status, finalURL, body)
}

func (c *indexChecker) fetch(ctx context.Context, target, acceptLanguage string) (int, string, []byte, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return 0, "", nil, ctx.Err()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("User-Agent", chromeUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", acceptLanguage)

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

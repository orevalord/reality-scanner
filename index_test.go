package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseGoogleIndex(t *testing.T) {
	tests := []struct {
		name     string
		domain   string
		status   int
		finalURL string
		body     string
		want     string
	}{
		{
			name:     "indexed redirect link",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `<a href="/url?q=https://example.com/page&amp;sa=U&amp;ved=abc">Example</a>`,
			want:     IndexYes,
		},
		{
			name:     "indexed direct subdomain link",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `<a href="https://www.example.com/about">About</a>`,
			want:     IndexYes,
		},
		{
			name:     "not indexed English",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `Your search - <b>site:example.com</b> - did not match any documents.`,
			want:     IndexNo,
		},
		{
			name:     "not indexed Russian",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `По вашему запросу ничего не найдено`,
			want:     IndexNo,
		},
		{
			name:     "sorry redirect is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/sorry/index?continue=abc",
			body:     `<a href="https://example.com/">Example</a>`,
			want:     IndexUnknown,
		},
		{
			name:     "consent redirect is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://consent.google.com/m?continue=abc",
			body:     `<a href="https://example.com/">Example</a>`,
			want:     IndexUnknown,
		},
		{
			name:     "http error is unknown",
			domain:   "example.com",
			status:   429,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `did not match any documents`,
			want:     IndexUnknown,
		},
		{
			name:     "unrecognized page is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `<html><body>Loading...</body></html>`,
			want:     IndexUnknown,
		},
		{
			name:     "unrelated link does not count",
			domain:   "example.com",
			status:   200,
			finalURL: "https://www.google.com/search?q=site%3Aexample.com",
			body:     `<a href="https://notexample.com/">Other</a>`,
			want:     IndexUnknown,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := parseGoogleIndex(test.domain, test.status, test.finalURL, []byte(test.body))
			if got != test.want {
				t.Fatalf("parseGoogleIndex() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseYandexIndex(t *testing.T) {
	tests := []struct {
		name     string
		domain   string
		status   int
		finalURL string
		body     string
		want     string
	}{
		{
			name:     "indexed direct link",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `<li class="serp-item"><a href="https://example.com/page">Example</a></li>`,
			want:     IndexYes,
		},
		{
			name:     "indexed serp item marker",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `<li class="serp-item"><span class="OrganicTitle-LinkText">Example</span></li>`,
			want:     IndexYes,
		},
		{
			name:     "not indexed Russian",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `<div class="serp-list_empty">Ничего не нашлось</div>`,
			want:     IndexNo,
		},
		{
			name:     "captcha redirect is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/showcaptchafast?d=abc",
			body:     `<a href="https://example.com/">Example</a>`,
			want:     IndexUnknown,
		},
		{
			name:     "smartcaptcha body is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `<div class="SmartCaptcha">confirm you are not a robot</div>`,
			want:     IndexUnknown,
		},
		{
			name:     "http error is unknown",
			domain:   "example.com",
			status:   503,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `Ничего не нашлось`,
			want:     IndexUnknown,
		},
		{
			name:     "unrecognized page is unknown",
			domain:   "example.com",
			status:   200,
			finalURL: "https://yandex.ru/search/?text=site%3Aexample.com",
			body:     `<html><body>Loading...</body></html>`,
			want:     IndexUnknown,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := parseYandexIndex(test.domain, test.status, test.finalURL, []byte(test.body))
			if got != test.want {
				t.Fatalf("parseYandexIndex() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestIndexLabel(t *testing.T) {
	tests := []struct {
		name string
		r    Result
		want string
	}{
		{"both", Result{GoogleIndex: IndexYes, YandexIndex: IndexYes}, "GY"},
		{"google", Result{GoogleIndex: IndexYes, YandexIndex: IndexNo}, "G"},
		{"yandex", Result{GoogleIndex: IndexNo, YandexIndex: IndexYes}, "Y"},
		{"neither", Result{GoogleIndex: IndexNo, YandexIndex: IndexNo}, "-"},
		{"unknown", Result{GoogleIndex: IndexUnknown, YandexIndex: IndexUnknown}, "?"},
		{"partial unknown", Result{GoogleIndex: IndexNo, YandexIndex: IndexUnknown}, "?"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := indexLabel(test.r); got != test.want {
				t.Fatalf("indexLabel() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestHasResultLink(t *testing.T) {
	body := []byte(`<a href="https://example.com/a">a</a><a href="https://sub.example.com/b">b</a>`)
	if !hasResultLink(body, "example.com") {
		t.Fatal("expected example.com link to match")
	}
	if hasResultLink(body, "other.com") {
		t.Fatal("unexpected match for other.com")
	}
	if hasResultLink([]byte(`<a href="https://notexample.com/">x</a>`), "example.com") {
		t.Fatal("suffix without dot boundary must not match")
	}
}

func TestParseGoogleAPIResponse(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name:   "indexed by items",
			status: 200,
			body:   `{"searchInformation":{"totalResults":"42"},"items":[{"link":"https://example.com/"}]}`,
			want:   IndexYes,
		},
		{
			name:   "indexed by total results",
			status: 200,
			body:   `{"searchInformation":{"totalResults":"3"}}`,
			want:   IndexYes,
		},
		{
			name:   "not indexed",
			status: 200,
			body:   `{"searchInformation":{"totalResults":"0"}}`,
			want:   IndexNo,
		},
		{
			name:   "api error",
			status: 403,
			body:   `{"error":{"code":403,"message":"quota exceeded"}}`,
			want:   IndexUnknown,
		},
		{
			name:   "error object with 200",
			status: 200,
			body:   `{"error":{"code":400,"message":"invalid request"}}`,
			want:   IndexUnknown,
		},
		{
			name:   "invalid json",
			status: 200,
			body:   `not json`,
			want:   IndexUnknown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := parseGoogleAPIResponse(test.status, []byte(test.body)); got != test.want {
				t.Fatalf("parseGoogleAPIResponse() = %q, want %q", got, test.want)
			}
		})
	}
}

func yandexAPIJSON(t *testing.T, rawXML string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string][]byte{"rawData": []byte(rawXML)})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseYandexAPIResponse(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   []byte
		want   string
	}{
		{
			name:   "indexed found",
			status: 200,
			body:   yandexAPIJSON(t, `<yandexsearch version="1.0"><response><found priority="all">123</found><results><grouping><group>...</group></grouping></results></response></yandexsearch>`),
			want:   IndexYes,
		},
		{
			name:   "indexed group only",
			status: 200,
			body:   yandexAPIJSON(t, `<yandexsearch version="1.0"><response><results><grouping><group>...</group></grouping></results></response></yandexsearch>`),
			want:   IndexYes,
		},
		{
			name:   "not indexed zero found",
			status: 200,
			body:   yandexAPIJSON(t, `<yandexsearch version="1.0"><response><found priority="all">0</found></response></yandexsearch>`),
			want:   IndexNo,
		},
		{
			name:   "not indexed error code",
			status: 200,
			body:   yandexAPIJSON(t, `<yandexsearch version="1.0"><response><error code="15">Nothing found</error></response></yandexsearch>`),
			want:   IndexNo,
		},
		{
			name:   "other error",
			status: 200,
			body:   yandexAPIJSON(t, `<yandexsearch version="1.0"><response><error code="4002">forbidden</error></response></yandexsearch>`),
			want:   IndexUnknown,
		},
		{
			name:   "http error",
			status: 401,
			body:   []byte(`{"code":16,"message":"bad key"}`),
			want:   IndexUnknown,
		},
		{
			name:   "invalid json",
			status: 200,
			body:   []byte(`not json`),
			want:   IndexUnknown,
		},
		{
			name:   "invalid xml in raw data",
			status: 200,
			body:   yandexAPIJSON(t, `<not-xml`),
			want:   IndexUnknown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := parseYandexAPIResponse(test.status, test.body); got != test.want {
				t.Fatalf("parseYandexAPIResponse() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestIndexCheckerUsesOfficialAPIs(t *testing.T) {
	var googleCalls, yandexCalls atomic.Int32
	checker := newIndexChecker(time.Second, indexConfig{
		GoogleKey:    "g-key",
		GoogleCX:     "g-cx",
		YandexKey:    "y-key",
		YandexFolder: "y-folder",
	})
	checker.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host {
		case "www.googleapis.com":
			googleCalls.Add(1)
			if got := req.URL.Query().Get("key"); got != "g-key" {
				t.Errorf("google key = %q", got)
			}
			if got := req.URL.Query().Get("cx"); got != "g-cx" {
				t.Errorf("google cx = %q", got)
			}
			if got := req.URL.Query().Get("q"); got != "site:example.com" {
				t.Errorf("google q = %q", got)
			}
			body = `{"searchInformation":{"totalResults":"5"},"items":[{"link":"https://example.com/"}]}`
		case "searchapi.api.cloud.yandex.net":
			yandexCalls.Add(1)
			if got := req.Header.Get("Authorization"); got != "Api-Key y-key" {
				t.Errorf("yandex authorization = %q", got)
			}
			var payload struct {
				Query struct {
					SearchType string `json:"searchType"`
					QueryText  string `json:"queryText"`
				} `json:"query"`
				FolderID       string `json:"folderId"`
				ResponseFormat string `json:"responseFormat"`
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Errorf("decode yandex request: %v", err)
			}
			if payload.Query.QueryText != "site:example.com" || payload.FolderID != "y-folder" {
				t.Errorf("yandex request = %+v", payload)
			}
			if payload.Query.SearchType != "SEARCH_TYPE_RU" || payload.ResponseFormat != "FORMAT_XML" {
				t.Errorf("yandex request enum fields = %+v", payload)
			}
			xml := `<yandexsearch version="1.0"><response><found priority="all">0</found></response></yandexsearch>`
			body = string(yandexAPIJSON(t, xml))
		default:
			t.Errorf("unexpected index host %q", req.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	// The first Yandex API request waits for the 1 rps limiter only when a
	// previous request was made, so this check returns immediately.
	start := time.Now()
	got := checker.Check(context.Background(), "example.com")
	if got.Google != IndexYes || got.Yandex != IndexNo {
		t.Fatalf("Check() = %+v, want Google=%s Yandex=%s", got, IndexYes, IndexNo)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("first API check took %v, expected no wait", elapsed)
	}
	if googleCalls.Load() != 1 || yandexCalls.Load() != 1 {
		t.Fatalf("API calls = google:%d yandex:%d, want 1 and 1",
			googleCalls.Load(), yandexCalls.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestIndexCheckerCheckAndCache(t *testing.T) {
	var googleCalls, yandexCalls atomic.Int32
	checker := newIndexChecker(time.Second, indexConfig{})
	checker.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host {
		case "www.google.com":
			googleCalls.Add(1)
			if got := req.URL.Query().Get("q"); got != "site:example.com" {
				t.Errorf("google q = %q, want site:example.com", got)
			}
			body = `<a href="/url?q=https://example.com/page&amp;sa=U">Example</a>`
		case "yandex.ru":
			yandexCalls.Add(1)
			if got := req.URL.Query().Get("text"); got != "site:example.com" {
				t.Errorf("yandex text = %q, want site:example.com", got)
			}
			body = `<div>Ничего не нашлось</div>`
		default:
			t.Errorf("unexpected index host %q", req.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	first := checker.Check(context.Background(), "example.com")
	if first.Google != IndexYes || first.Yandex != IndexNo {
		t.Fatalf("first Check() = %+v, want Google=%s Yandex=%s", first, IndexYes, IndexNo)
	}

	second := checker.Check(context.Background(), "EXAMPLE.COM.")
	if second != first {
		t.Fatalf("cached Check() = %+v, want %+v", second, first)
	}
	if googleCalls.Load() != 1 || yandexCalls.Load() != 1 {
		t.Fatalf("index requests = google:%d yandex:%d, want 1 and 1",
			googleCalls.Load(), yandexCalls.Load())
	}
}

package main

import (
	"context"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestIndexCheckerCheckAndCache(t *testing.T) {
	var googleCalls, yandexCalls atomic.Int32
	checker := newIndexChecker(time.Second)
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

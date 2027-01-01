package main

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"testing"
)

func TestServer(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, d := range []string{DEFAULT_DATA, DEFAULT_CACHE_DIR} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("cache/hosts.txt", []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newHandler(false)
	for _, tt := range []struct {
		method, path string
		code         int
		loc          string
	}{
		{"GET", "/", 302, "/home.html"}, {"GET", "/ping/?a=1", 301, "/ping?a=1"}, {"GET", "/stats", 200, ""},
		{"GET", "/list", 200, ""}, {"HEAD", "/data/hosts.txt", 200, ""}, {"GET", "/data", 301, "/data/"},
		{"GET", "/data/no.txt", 404, ""}, {"HEAD", "/ping", 404, ""}, {"POST", "/", 404, ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
		if w.Code != tt.code || w.Header().Get("Location") != tt.loc {
			t.Errorf("%s %s: %d %v", tt.method, tt.path, w.Code, w.Header())
		}
	}
	for path, want := range map[string]string{"/ping": "pong", "/data/hosts.txt": "example"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		gz, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(gz)
		gz.Close()
		if err != nil || w.Code != 200 || string(b) != want || w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("%s: %d %q %v", path, w.Code, b, err)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/home.html", nil))
	etag := w.Header().Get("ETag")
	if w.Code != 200 || etag == "" || w.Header().Get("Cache-Control") != DEFAULT_CACHE_RULE {
		t.Fatal(w.Result())
	}
	r := httptest.NewRequest("GET", "/home.html", nil)
	r.Header.Set("If-None-Match", etag)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal(w.Result())
	}
	w = httptest.NewRecorder()
	newHandler(true).ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("ETag") != "" {
		t.Fatal(w.Result())
	}
}

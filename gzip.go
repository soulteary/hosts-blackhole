package main

import (
	"compress/gzip"
	"net/http"
	"path"
	"strings"
)

func acceptsGzip(r *http.Request) bool {
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || strings.Contains(r.Header.Get("Connection"), "Upgrade") {
		return false
	}
	switch path.Ext(r.URL.Path) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return false
	}
	return true
}

// Choose the encoding on the first write, when both the status and the
// presence of a body are known. Leave errors and pre-encoded content alone.
type encodedWriter struct {
	http.ResponseWriter
	status int
	sent   bool
	gz     *gzip.Writer
}

func (w *encodedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *encodedWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	if code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
}

func (w *encodedWriter) send(body bool) {
	if w.sent {
		return
	}
	w.sent = true
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if body && w.status != http.StatusNotModified && w.status < 400 && w.status != http.StatusNoContent && w.Header().Get("Content-Encoding") == "" {
		w.Header().Del("Content-Length")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		w.gz = gzip.NewWriter(w.ResponseWriter)
	}
	w.ResponseWriter.WriteHeader(w.status)
}

func (w *encodedWriter) Write(b []byte) (int, error) {
	w.send(true)
	if w.gz != nil {
		return w.gz.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *encodedWriter) close() {
	w.send(false)
	if w.gz != nil {
		w.gz.Close()
	}
}

package logger

/*
MIT License

Copyright (c) 2016 Stéphane Depierrepont

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

*/

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

type recorded struct {
	http.ResponseWriter
	status, size int
}

func (w *recorded) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *recorded) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *recorded) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.size += n
	return n, err
}

func clientIP(r *http.Request) string {
	for _, h := range []string{"X-Forwarded-For", "X-Real-IP"} {
		ip, _, _ := strings.Cut(r.Header.Get(h), ",")
		if ip = strings.TrimSpace(ip); net.ParseIP(ip) != nil {
			return ip
		}
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return ip
}

func Logger(logger logrus.FieldLogger, next http.Handler) http.Handler {
	host, _ := os.Hostname()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := &recorded{ResponseWriter: w}
		start := time.Now()
		defer func() {
			if err := recover(); err != nil {
				if err == http.ErrAbortHandler {
					panic(err)
				}
				logger.Error(err)
				out.WriteHeader(http.StatusInternalServerError)
			}
			latency := int(math.Ceil(float64(time.Since(start)) / float64(time.Millisecond)))
			ip := clientIP(r)
			entry := logger.WithFields(logrus.Fields{
				"hostname": host, "statusCode": out.status, "latency": latency, "clientIP": ip,
				"method": r.Method, "path": r.URL.Path, "referer": r.Referer(), "dataLength": out.size, "userAgent": r.UserAgent(),
			})
			msg := fmt.Sprintf("%s - %s [%s] \"%s %s\" %d %d \"%s\" \"%s\" (%dms)", ip, host, time.Now().Format("02/Jan/2006:15:04:05 -0700"), r.Method, r.URL.Path, out.status, out.size, r.Referer(), r.UserAgent(), latency)
			switch {
			case out.status >= 500:
				entry.Error(msg)
			case out.status >= 400:
				entry.Warn(msg)
			default:
				entry.Info(msg)
			}
		}()
		next.ServeHTTP(out, r)
	})
}

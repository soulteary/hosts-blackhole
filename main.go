//go:build go1.8
// +build go1.8

package main

import (
	"context" //#nosec
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sync"

	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	env "github.com/caarlos0/env/v6"

	"github.com/soulteary/hosts-blackhole/internal/logger"
	"github.com/soulteary/hosts-blackhole/internal/version"
	"github.com/soulteary/hosts-blackhole/pkg/crypto"
	"github.com/soulteary/hosts-blackhole/pkg/provider"
	"github.com/soulteary/hosts-blackhole/pkg/system"
	flag "github.com/spf13/pflag"
)

const (
	DEFAULT_HOMEPAGE   string = "home.html"
	DEFAULT_FAVICON           = "favicon.ico"
	DEFAULT_DATA              = "data"
	DEFAULT_LIST              = "list"
	DEFAULT_PING              = "ping"
	DEFAULT_STATS             = "stats"
	DEFAULT_PURGE             = "purge"
	DEFAULT_CACHE_RULE        = "public, max-age=31536000"
	DEFAULT_CACHE_DIR         = "cache"
	DEFAULT_CACHE_FILE        = "hosts.txt"
)

const (
	ROUTE_DEFAULT  string = "/"
	ROUTE_HOMEPAGE        = "/" + DEFAULT_HOMEPAGE
	ROUTE_FAVICON         = "/" + DEFAULT_FAVICON
	ROUTE_DATA            = "/" + DEFAULT_DATA
	ROUTE_LIST            = "/" + DEFAULT_LIST
	ROUTE_PING            = "/" + DEFAULT_PING
	ROUTE_STATS           = "/" + DEFAULT_STATS
	ROUTE_PURGE           = "/" + DEFAULT_PURGE
)

//go:embed home.html
var EmbedHomepage embed.FS

//go:embed list.html
var EmbedListpage embed.FS

//go:embed favicon.ico
var EmbedFavicon embed.FS

var appPort = 8345
var appDebug = false

type EnvConfig struct {
	Port  int  `env:"HBH_PORT" envDefault:"8345"`
	Debug bool `env:"HBH_DEBUG" envDefault:"false"`
}

var RuleDir = ""
var CacheDir = ""

func configure() {
	log := logger.GetLogger()

	RuleDir = filepath.Join(".", DEFAULT_DATA)
	err := os.MkdirAll(RuleDir, os.ModePerm)
	if err != nil {
		log.Fatal("程序无法创建数据目录: ", err)
	}

	CacheDir = filepath.Join(".", DEFAULT_CACHE_DIR)
	err = os.MkdirAll(CacheDir, os.ModePerm)
	if err != nil {
		log.Fatal("程序无法创建缓存目录: ", err)
	}

	userEnv := EnvConfig{}
	_ = env.Parse(&userEnv)

	flag.IntVar(&appPort, "port", appPort, "web port")
	flag.BoolVar(&appDebug, "debug", appDebug, "enable debug mode")
	flag.Parse()

	userArgs := os.Args[1:]

	if len(userArgs) == 0 {
		if userEnv.Port != 8345 {
			fmt.Println("update env port")
			appPort = userEnv.Port
		}
		if userEnv.Debug != false {
			appDebug = userEnv.Debug
		}
	} else {
		for _, args := range userArgs {
			if !(strings.Contains(args, "--port")) {
				if userEnv.Port != 8345 {
					fmt.Println("update env port")
					appPort = userEnv.Port
				}
			}
			if !(strings.Contains(args, "--debug")) {
				if userEnv.Debug != false {
					appDebug = userEnv.Debug
				}
			}
		}
	}
}

func main() {
	configure()
	log := logger.GetLogger()
	port := strconv.Itoa(appPort)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           newHandler(appDebug),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
	}
	log.Info("服务监听端口：", appPort)

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("程序启动出错: %s\n", err)
		}
	}()
	log.Println("程序版本:", version.VERSION)
	log.Println("程序已启动完毕 🚀")

	<-ctx.Done()

	stop()

	log.Println("程序正在关闭中，如需立即结束请按 CTRL+C")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatal("程序强制关闭: ", err)
	}

	log.Println("期待与你的再次相遇 ❤️")

}

func newHandler(debug bool) http.Handler {
	log := logger.GetLogger()
	cache := http.Dir(DEFAULT_CACHE_DIR)
	files := http.StripPrefix(ROUTE_DATA, http.FileServer(cache))
	home := http.FileServer(http.FS(EmbedHomepage))
	icon := http.FileServer(http.FS(EmbedFavicon))
	etag := crypto.ETag([]byte(time.Now().String()))
	var purgeMu sync.Mutex
	routes := map[string]http.HandlerFunc{
		ROUTE_DEFAULT:  func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, ROUTE_HOMEPAGE, http.StatusFound) },
		ROUTE_HOMEPAGE: home.ServeHTTP,
		ROUTE_FAVICON:  icon.ServeHTTP,
		ROUTE_PING:     func(w http.ResponseWriter, r *http.Request) { writeText(w, "pong") },
		ROUTE_STATS:    func(w http.ResponseWriter, r *http.Request) { writeText(w, system.Stats(false)) },
		ROUTE_PURGE: func(w http.ResponseWriter, r *http.Request) {
			// Purge updates the provider's shared cache hash and the same output file.
			purgeMu.Lock()
			defer purgeMu.Unlock()
			files, err := os.ReadDir(DEFAULT_DATA)
			if err != nil {
				log.Error(err)
				w.WriteHeader(500)
				return
			}
			var filesPath []string
			for _, file := range files {
				if strings.HasSuffix(file.Name(), ".txt") {
					filesPath = append(filesPath, filepath.Join(RuleDir, file.Name()))
				}
			}
			cacheFile := filepath.Join(CacheDir, DEFAULT_CACHE_FILE)
			if _, err := os.Stat(cacheFile); os.IsNotExist(err) {
				provider.ResetCacheHash()
			}
			if content, ok := provider.Purge(filesPath); ok {
				if err := os.WriteFile(cacheFile, []byte(strings.Join(content, "\n")), 0600); err != nil {
					log.Error(err)
					w.WriteHeader(500)
					return
				}
				system.ManualGC()
			}
			http.Redirect(w, r, ROUTE_LIST, http.StatusFound)
		},
		ROUTE_LIST: func(w http.ResponseWriter, r *http.Request) {
			tmpl, _ := EmbedListpage.ReadFile("list.html")
			files, err := os.ReadDir(DEFAULT_CACHE_DIR)
			if err != nil {
				log.Error(err)
				w.WriteHeader(500)
				return
			}
			var paths []string
			for _, file := range files {
				if strings.HasSuffix(file.Name(), ".txt") {
					paths = append(paths, filepath.Join(RuleDir, file.Name()))
				}
			}
			data, _ := json.Marshal(paths)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, strings.Replace(string(tmpl), "%DATA%", string(data), 1))
		},
	}
	return logger.Logger(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && strings.HasSuffix(p, "/") && routes[strings.TrimSuffix(p, "/")] != nil {
			redirectSlash(w, r, strings.TrimSuffix(p, "/"))
			return
		}
		fileMethod := r.Method == http.MethodGet || r.Method == http.MethodHead
		if fileMethod && p == ROUTE_DATA {
			redirectSlash(w, r, p+"/")
			return
		}
		if !debug {
			if p == ROUTE_HOMEPAGE || p == ROUTE_FAVICON {
				w.Header().Set("Cache-Control", DEFAULT_CACHE_RULE)
				w.Header().Set("ETag", etag)
				if strings.Contains(r.Header.Get("If-None-Match"), etag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
			}
			if acceptsGzip(r) {
				out := &encodedWriter{ResponseWriter: w}
				defer out.close()
				w = out
			}
		}
		if fileMethod && strings.HasPrefix(p, ROUTE_DATA+"/") {
			f, err := cache.Open(strings.TrimPrefix(p, ROUTE_DATA))
			if err != nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.Close()
			files.ServeHTTP(w, r)
			return
		}
		if handler := routes[p]; r.Method == http.MethodGet && handler != nil {
			handler(w, r)
			return
		}
		if !debug && acceptsGzip(r) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		notFound(w)
	}))
}

func writeText(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, s)
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, "404 page not found")
}

// Preserve the query and a reverse proxy's mount point when fixing a slash.
func redirectSlash(w http.ResponseWriter, r *http.Request, target string) {
	u := *r.URL
	u.Path = target
	if prefix := path.Clean(r.Header.Get("X-Forwarded-Prefix")); prefix != "." {
		prefix = strings.Map(func(c rune) rune {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/' || c == '-' {
				return c
			}
			return -1
		}, prefix)
		u.Path = path.Join("/", prefix, target)
		if strings.HasSuffix(target, "/") && u.Path != "/" {
			u.Path += "/"
		}
	}
	code := http.StatusTemporaryRedirect
	if r.Method == http.MethodGet {
		code = http.StatusMovedPermanently
	}
	http.Redirect(w, r, u.String(), code)
}

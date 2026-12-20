package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/kkato/radipod/internal/feed"
	"github.com/kkato/radipod/internal/store"
)

type Config struct {
	BaseURL, Title, ImageURL, User, Password string
	Feeds                                    []Feed
}

// Feed is a per-program feed served at /feeds/{Slug}.xml.
type Feed struct {
	Slug, Title, ImageURL string
	Match                 func(store.Episode) bool
}

func New(s *store.Store, cfg Config) (http.Handler, error) {
	base, err := feed.ValidateBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Title) == "" {
		return nil, fmt.Errorf("feed title is required")
	}
	if err := feed.ValidateImageURL(cfg.ImageURL); err != nil {
		return nil, err
	}
	feeds := map[string]Feed{}
	for _, f := range cfg.Feeds {
		if !store.ValidID(f.Slug) || strings.TrimSpace(f.Title) == "" || f.Match == nil {
			return nil, fmt.Errorf("feed %q needs a valid slug, title, and matcher", f.Slug)
		}
		if _, dup := feeds[f.Slug]; dup {
			return nil, fmt.Errorf("duplicate feed %q", f.Slug)
		}
		if err := feed.ValidateImageURL(f.ImageURL); err != nil {
			return nil, err
		}
		feeds[f.Slug] = f
	}
	if (cfg.User == "") != (cfg.Password == "") {
		return nil, fmt.Errorf("set both RADIPOD_HTTP_USER and RADIPOD_HTTP_PASSWORD")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, cfg.Title+"\n"+base+"/feed.xml")
		for _, f := range cfg.Feeds {
			fmt.Fprintln(w, "\n"+f.Title+"\n"+base+"/feeds/"+f.Slug+".xml")
		}
	})
	serveFeed := func(w http.ResponseWriter, title, imageURL string, match func(store.Episode) bool) {
		episodes, err := s.List()
		if err != nil {
			log.Printf("read episodes: %v", err)
			http.Error(w, "cannot read episodes", 500)
			return
		}
		if match != nil {
			var selected []store.Episode
			for _, e := range episodes {
				if match(e) {
					selected = append(selected, e)
				}
			}
			episodes = selected
		}
		data, err := feed.Generate(episodes, base, title, imageURL)
		if err != nil {
			log.Printf("generate feed: %v", err)
			http.Error(w, "cannot generate feed", 500)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		if cfg.User == "" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	}
	mux.HandleFunc("GET /feed.xml", func(w http.ResponseWriter, r *http.Request) {
		serveFeed(w, cfg.Title, cfg.ImageURL, nil)
	})
	mux.HandleFunc("GET /feeds/{file}", func(w http.ResponseWriter, r *http.Request) {
		f, ok := feeds[strings.TrimSuffix(r.PathValue("file"), ".xml")]
		if !ok || !strings.HasSuffix(r.PathValue("file"), ".xml") {
			http.NotFound(w, r)
			return
		}
		serveFeed(w, f.Title, f.ImageURL, f.Match)
	})
	mux.HandleFunc("GET /media/{file}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !strings.HasSuffix(name, ".m4a") {
			http.NotFound(w, r)
			return
		}
		id := strings.TrimSuffix(name, ".m4a")
		if !store.ValidID(id) {
			http.NotFound(w, r)
			return
		}
		f, err := s.OpenAudio(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			http.Error(w, "cannot read audio", 500)
			return
		}
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, info.ModTime(), f)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.User != "" {
			w.Header().Set("Cache-Control", "private, no-store")
			user, pass, ok := r.BasicAuth()
			u, p := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
			wantU, wantP := sha256.Sum256([]byte(cfg.User)), sha256.Sum256([]byte(cfg.Password))
			valid := subtle.ConstantTimeCompare(u[:], wantU[:]) & subtle.ConstantTimeCompare(p[:], wantP[:])
			if !ok || valid != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="radipod", charset="UTF-8"`)
				http.Error(w, "authentication required", 401)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), nil
}

package server

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kkato/radipod/internal/feed"
	"github.com/kkato/radipod/internal/store"
)

func TestFeedAndAudioDownload(t *testing.T) {
	s, _ := store.New(t.TempDir())
	start := time.Date(2026, 10, 16, 1, 0, 0, 0, time.FixedZone("JST", 9*3600))
	e := store.Episode{ID: "LFR_20261016010000", Station: "LFR", Title: "ラジオ & <音楽>", Description: "説明 <br> テスト", Start: start, End: start.Add(time.Minute)}
	_, err := s.Save(e, func(path string) (float64, error) { return 60, os.WriteFile(path, []byte("0123456789"), 0600) })
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, Config{BaseURL: "http://radio.example:8080", Title: "radipod", ImageURL: "https://images.example/cover.png"})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/feed.xml", nil))
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/rss+xml") {
		t.Fatal(w)
	}
	var rss feed.RSS
	if err := xml.Unmarshal(w.Body.Bytes(), &rss); err != nil {
		t.Fatal(err)
	}
	if len(rss.Channel.Items) != 1 {
		t.Fatal(rss)
	}
	if rss.Channel.Image == nil || rss.Channel.Image.URL != "https://images.example/cover.png" {
		t.Fatal("server did not include configured artwork")
	}
	item := rss.Channel.Items[0]
	if item.Title != e.Title || item.GUID.IsPermaLink != "false" || item.GUID.Value != "radipod:"+e.ID || item.Enclosure.Length != "10" || item.Enclosure.Type != "audio/mp4" || item.Enclosure.URL != "http://radio.example:8080/media/"+e.ID+".m4a" {
		t.Fatal(item)
	}
	if _, err := time.Parse(time.RFC1123Z, item.PubDate); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "HEAD"} {
		r := httptest.NewRequest(method, "/media/"+e.ID+".m4a", nil)
		r.Header.Set("Range", "bytes=2-5")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusPartialContent || w.Header().Get("Content-Range") != "bytes 2-5/10" {
			t.Fatal(w)
		}
		if method == "GET" && w.Body.String() != "2345" {
			t.Fatal(w.Body.String())
		}
		if method == "HEAD" && w.Body.Len() != 0 {
			t.Fatal("HEAD returned a body")
		}
	}
	for _, path := range []string{"/media/episode.json", "/media/.pending.m4a", "/media/missing.m4a", "/episodes/" + e.ID + "/episode.json"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	// Changing the serving address must not change episode identity.
	es, _ := s.List()
	changed, err := feed.Generate(es, "https://different.example", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	var rss2 feed.RSS
	_ = xml.Unmarshal(changed, &rss2)
	if rss2.Channel.Items[0].GUID != item.GUID {
		t.Fatal("GUID changed with host")
	}
}

func TestAuthenticationCoversFeedAndMedia(t *testing.T) {
	s, _ := store.New(t.TempDir())
	e := store.Episode{ID: "TBS_20261011100000", Station: "TBS", Title: "test", Start: time.Now(), End: time.Now().Add(time.Minute)}
	if _, err := s.Save(e, func(path string) (float64, error) { return 60, os.WriteFile(path, []byte("0123456789"), 0600) }); err != nil {
		t.Fatal(err)
	}
	all := func(store.Episode) bool { return true }
	h, err := New(s, Config{BaseURL: "http://example.com", Title: "test", User: "user", Password: "secret", Feeds: []Feed{{Slug: "show", Title: "show", Match: all}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/feed.xml", "/feeds/show.xml", "/media/" + e.ID + ".m4a", "/"} {
		for _, method := range []string{"GET", "HEAD"} {
			for _, password := range []string{"", "wrong", "secret"} {
				r := httptest.NewRequest(method, path, nil)
				if password != "" {
					r.SetBasicAuth("user", password)
				}
				media := strings.HasPrefix(path, "/media/")
				if media {
					r.Header.Set("Range", "bytes=2-5")
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				want := http.StatusUnauthorized
				if password == "secret" {
					want = http.StatusOK
					if media {
						want = http.StatusPartialContent
					}
				}
				if w.Code != want {
					t.Fatalf("%s %s: status=%d, want=%d", method, path, w.Code, want)
				}
				if w.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatalf("%s %s: authenticated content may be cached", method, path)
				}
				if password == "secret" && media && method == "GET" && w.Body.String() != "2345" {
					t.Fatalf("unexpected range body: %q", w.Body.String())
				}
			}
		}
	}
	if _, err := New(s, Config{BaseURL: "http://example.com", Title: "test", User: "user"}); err == nil {
		t.Fatal("accepted partial credentials")
	}
}

func TestNoPendingOrCorruptAudioPublished(t *testing.T) {
	s, _ := store.New(t.TempDir())
	h, _ := New(s, Config{BaseURL: "http://example.com", Title: "test"})
	_ = os.Mkdir(s.Dir+"/.pending-test", 0700)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/feed.xml", nil))
	if w.Code != 200 {
		t.Fatal(w)
	}
	if strings.Contains(w.Body.String(), "<item>") {
		t.Fatal("pending file published")
	}
	_ = os.Mkdir(s.Dir+"/corrupt", 0700)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/feed.xml", nil))
	if w.Code != 500 {
		t.Fatal("corrupt store was silently ignored")
	}
	b, _ := io.ReadAll(w.Result().Body)
	if strings.Contains(string(b), s.Dir) {
		t.Fatal("filesystem path leaked")
	}
}

func TestProgramFeedsFilterEpisodesAndUseOwnArtwork(t *testing.T) {
	s, _ := store.New(t.TempDir())
	start := time.Date(2026, 12, 20, 1, 0, 0, 0, time.FixedZone("JST", 9*3600))
	for _, e := range []store.Episode{
		{ID: "LFR_20261220010000", Station: "LFR", Title: "オードリーのオールナイトニッポン", Start: start, End: start.Add(time.Hour)},
		{ID: "TBS_20261220100000", Station: "TBS", Title: "安住紳一郎の日曜天国", Start: start.Add(9 * time.Hour), End: start.Add(10 * time.Hour)},
	} {
		if _, err := s.Save(e, func(path string) (float64, error) { return 60, os.WriteFile(path, []byte("0123456789"), 0600) }); err != nil {
			t.Fatal(err)
		}
	}
	lfr := func(e store.Episode) bool { return e.Station == "LFR" }
	h, err := New(s, Config{BaseURL: "http://radio.example", Title: "radipod", ImageURL: "https://images.example/all.png", Feeds: []Feed{
		{Slug: "audrey", Title: "オードリー", ImageURL: "https://images.example/audrey.png", Match: lfr},
	}})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/feeds/audrey.xml")
	var rss feed.RSS
	if err := xml.Unmarshal(w.Body.Bytes(), &rss); w.Code != 200 || err != nil {
		t.Fatal(w.Code, err)
	}
	if rss.Channel.Title != "オードリー" || rss.Channel.Image == nil || rss.Channel.Image.URL != "https://images.example/audrey.png" || !strings.Contains(w.Body.String(), `<itunes:image href="https://images.example/audrey.png">`) {
		t.Fatal(rss.Channel)
	}
	if len(rss.Channel.Items) != 1 || rss.Channel.Items[0].GUID.Value != "radipod:LFR_20261220010000" {
		t.Fatal(rss.Channel.Items)
	}
	var combined feed.RSS
	if err := xml.Unmarshal(get("/feed.xml").Body.Bytes(), &combined); err != nil || len(combined.Channel.Items) != 2 {
		t.Fatal("combined feed must keep every episode", err)
	}
	for _, path := range []string{"/feeds/unknown.xml", "/feeds/audrey", "/feeds/audrey.rss"} {
		if w := get(path); w.Code != http.StatusNotFound {
			t.Fatalf("%s: status=%d", path, w.Code)
		}
	}
	if body := get("/").Body.String(); !strings.Contains(body, "http://radio.example/feeds/audrey.xml") {
		t.Fatal(body)
	}
	for _, bad := range [][]Feed{
		{{Slug: "../x", Title: "x", Match: lfr}},
		{{Slug: "x", Title: " ", Match: lfr}},
		{{Slug: "x", Title: "x"}},
		{{Slug: "x", Title: "x", Match: lfr, ImageURL: "file:///x.png"}},
		{{Slug: "x", Title: "x", Match: lfr}, {Slug: "x", Title: "y", Match: lfr}},
	} {
		if _, err := New(s, Config{BaseURL: "http://radio.example", Title: "radipod", Feeds: bad}); err == nil {
			t.Fatalf("accepted invalid feeds %+v", bad)
		}
	}
}

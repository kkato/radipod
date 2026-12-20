package config

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kkato/radipod/internal/feed"
	"github.com/kkato/radipod/internal/radiko"
)

type Rule struct {
	Station string `json:"station"`
	Match   string `json:"match"`
	// Feed optionally publishes matching episodes at /feeds/{Feed}.xml
	// with their own Title and ImageURL, in addition to /feed.xml.
	Feed     string `json:"feed,omitempty"`
	Title    string `json:"title,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

// Matches reports whether a program on station with title is selected by r.
func (r Rule) Matches(station, title string) bool {
	return station == r.Station && strings.Contains(strings.ToLower(title), strings.ToLower(r.Match))
}

// ProgramFeed is a per-program feed built from the rules that name it.
type ProgramFeed struct {
	Slug, Title, ImageURL string
	Rules                 []Rule
}

var feedSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ProgramFeeds groups rules by feed slug in order of first appearance.
func (c Config) ProgramFeeds() []ProgramFeed {
	var feeds []ProgramFeed
	index := map[string]int{}
	for _, r := range c.Rules {
		if r.Feed == "" {
			continue
		}
		i, ok := index[r.Feed]
		if !ok {
			i = len(feeds)
			index[r.Feed] = i
			feeds = append(feeds, ProgramFeed{Slug: r.Feed})
		}
		if feeds[i].Title == "" {
			feeds[i].Title = r.Title
		}
		if feeds[i].ImageURL == "" {
			feeds[i].ImageURL = r.ImageURL
		}
		feeds[i].Rules = append(feeds[i].Rules, r)
	}
	return feeds
}

type Config struct {
	DataDir       string `json:"data_dir"`
	Listen        string `json:"listen"`
	BaseURL       string `json:"base_url"`
	Title         string `json:"title"`
	ImageURL      string `json:"image_url"`
	PollInterval  string `json:"poll_interval"`
	LookbackDays  int    `json:"lookback_days"`
	RecordTimeout string `json:"record_timeout"`
	Rules         []Rule `json:"rules"`
}

func Load(path string) (Config, error) {
	c := Config{DataDir: "data", Listen: "127.0.0.1:8080", Title: "radipod", PollInterval: "30m", LookbackDays: 2, RecordTimeout: "30m"}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("config: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("config must contain one JSON object")
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	if !filepath.IsAbs(c.DataDir) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return c, err
		}
		c.DataDir = filepath.Join(filepath.Dir(abs), c.DataDir)
	}
	return c, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.DataDir) == "" || strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("data_dir and title must not be empty")
	}
	if _, err := feed.ValidateBaseURL(c.BaseURL); err != nil {
		return err
	}
	if err := feed.ValidateImageURL(c.ImageURL); err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return fmt.Errorf("listen must be host:port: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("invalid listen port")
	}
	interval, err := time.ParseDuration(c.PollInterval)
	if err != nil || interval < time.Minute || interval > 24*time.Hour {
		return fmt.Errorf("poll_interval must be between 1m and 24h")
	}
	timeout, err := time.ParseDuration(c.RecordTimeout)
	if err != nil || timeout <= 0 || timeout > 24*time.Hour {
		return fmt.Errorf("record_timeout must be positive and at most 24h")
	}
	if c.LookbackDays < 1 || c.LookbackDays > 7 {
		return fmt.Errorf("lookback_days must be between 1 and 7 (including current broadcast day)")
	}
	for i, r := range c.Rules {
		if err := radiko.ValidateStation(r.Station); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
		if strings.TrimSpace(r.Match) == "" {
			return fmt.Errorf("rule %d: match must not be blank", i+1)
		}
		if r.Feed == "" {
			if r.Title != "" || r.ImageURL != "" {
				return fmt.Errorf("rule %d: title and image_url require feed", i+1)
			}
			continue
		}
		if !feedSlugPattern.MatchString(r.Feed) {
			return fmt.Errorf("rule %d: feed must be 1-64 lowercase letters, digits, or hyphens", i+1)
		}
		if err := feed.ValidateImageURL(r.ImageURL); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	for _, f := range c.ProgramFeeds() {
		if strings.TrimSpace(f.Title) == "" {
			return fmt.Errorf("feed %q: title is required", f.Slug)
		}
		for _, r := range f.Rules {
			if (r.Title != "" && r.Title != f.Title) || (r.ImageURL != "" && r.ImageURL != f.ImageURL) {
				return fmt.Errorf("feed %q: rules disagree on title or image_url", f.Slug)
			}
		}
	}
	return nil
}

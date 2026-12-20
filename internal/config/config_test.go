package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefaultsAndRelativeDataPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"base_url":"http://radio.local:8080","image_url":"https://images.example/cover.png","rules":[{"station":"LFR","match":"番組"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.DataDir != filepath.Join(dir, "data") || c.LookbackDays != 2 || c.PollInterval != "30m" || c.ImageURL != "https://images.example/cover.png" {
		t.Fatal(c)
	}
}

func TestRejectsConfigurationMistakes(t *testing.T) {
	for _, fragment := range []string{
		`"poll_interval":"0s"`, `"poll_interval":"bad"`, `"lookback_days":0`, `"lookback_days":8`,
		`"record_timeout":"0s"`, `"record_timeout":"25h"`, `"listen":"127.0.0.1"`, `"listen":":99999"`,
		`"data_dir":""`, `"title":" "`, `"poll_intervel":"1m"`,
		`"image_url":"file:///cover.png"`,
		`"rules":[{"station":"../bad","match":"番組"}]`, `"rules":[{"station":"LFR","match":" "}]`,
		`"rules":[{"station":"LFR","match":"番組","title":"番組"}]`,
		`"rules":[{"station":"LFR","match":"番組","feed":"Show"}]`,
		`"rules":[{"station":"LFR","match":"番組","feed":"show"}]`,
		`"rules":[{"station":"LFR","match":"番組","feed":"show","title":"番組","image_url":"ftp://x/y.png"}]`,
		`"rules":[{"station":"LFR","match":"a","feed":"show","title":"A"},{"station":"LFR","match":"b","feed":"show","title":"B"}]`,
	} {
		t.Run(fragment, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			_ = os.WriteFile(path, []byte(`{"base_url":"http://radio.local",`+fragment+`}`), 0600)
			if _, err := Load(path); err == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "config.json")
	_ = os.WriteFile(path, []byte(`{"base_url":"http://radio.local"} {}`), 0600)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "one JSON") {
		t.Fatal(err)
	}
}

func TestProgramFeedsGroupRulesBySlug(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	_ = os.WriteFile(path, []byte(`{"base_url":"http://radio.local","rules":[
		{"station":"LFR","match":"オードリー","feed":"audrey","title":"オードリー","image_url":"https://images.example/a.png"},
		{"station":"TBS","match":"日曜天国"},
		{"station":"LFR","match":"オードリーSP","feed":"audrey"},
		{"station":"JOAK","match":"好きにさせるかッ","feed":"tokyo03","title":"東京03"}
	]}`), 0600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	feeds := c.ProgramFeeds()
	if len(feeds) != 2 || feeds[0].Slug != "audrey" || feeds[0].Title != "オードリー" || feeds[0].ImageURL != "https://images.example/a.png" || len(feeds[0].Rules) != 2 || feeds[1].Slug != "tokyo03" || feeds[1].ImageURL != "" {
		t.Fatalf("%+v", feeds)
	}
	r := c.Rules[3]
	if !r.Matches("JOAK", "東京０３の好きにさせるかッ！年末ＳＰ") || r.Matches("TBS", "東京０３の好きにさせるかッ！") || r.Matches("JOAK", "別番組") {
		t.Fatal("rule matching is wrong")
	}
}

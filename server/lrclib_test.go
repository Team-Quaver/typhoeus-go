package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBestCloudSearchMatchPrefersExactAlbum(t *testing.T) {
	raw := json.RawMessage(`{"body":{"song":[
		{"mid":"BADALB","title":"专辑曲","singer":[{"name":"LR歌手","mid":"LR1"}],"album":{"name":"错误专辑","mid":"WA"}},
		{"mid":"GOODALB","title":"专辑曲","singer":[{"name":"LR歌手","mid":"LR1"}],"album":{"name":"正确专辑","mid":"GA"}}
	]}}`)
	meta := cloudMeta{Title: "专辑曲", Artist: "LR歌手", Album: "正确专辑"}
	best, score := bestCloudSearchMatch(meta, raw)

	if best == nil || strOf(best, "mid") != "GOODALB" {
		t.Fatalf("应选专辑精确命中的候选，got %v", best)
	}
	if score < cloudScoreTitleExact+cloudScoreArtistExact+cloudScoreAlbumExact {
		t.Fatalf("专辑精确命中应带全权重，score=%v", score)
	}
}

func TestBestCloudSearchMatchHalvesFuzzyWeights(t *testing.T) {
	raw := json.RawMessage(`{"body":{"song":[
		{"mid":"FUZZY","title":"专辑曲","singer":[{"name":"LR歌手乐队","mid":"LR9"}],"album":{"name":"正确专辑（现场版）","mid":"GA2"}}
	]}}`)
	meta := cloudMeta{Title: "专辑曲", Artist: "LR歌手", Album: "正确专辑"}
	best, score := bestCloudSearchMatch(meta, raw)

	if best == nil || strOf(best, "mid") != "FUZZY" {
		t.Fatalf("模糊命中仍应可用，got %v", best)
	}
	want := cloudScoreTitleExact + cloudScoreArtistFuzzy + cloudScoreAlbumFuzzy
	if score != want {
		t.Fatalf("模糊权重应减半：got %v want %v", score, want)
	}
}

func TestFetchLrclibLyricPrefersExactAlbum(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/get":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"name":"TrackNotFound"}`))
		case "/api/search":
			w.Header().Set("content-type", "application/json")
			_, _ = w.Write([]byte(`[
				{"trackName":"专辑曲","artistName":"LR歌手","albumName":"错误专辑","duration":120,"syncedLyrics":"[00:01.00]错误歌词"},
				{"trackName":"专辑曲","artistName":"LR歌手","albumName":"正确专辑","duration":120,"syncedLyrics":"[00:02.00]正确歌词"}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("QUAVER_LRCLIB_API", srv.URL)

	lyric, err := fetchLrclibLyric(t.Context(), "专辑曲", "LR歌手", "正确专辑", 120)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if lyric != "[00:02.00]正确歌词" {
		t.Fatalf("应选专辑精确命中的歌词，got %q", lyric)
	}
}

func TestFetchLrclibLyricRejectsPlainOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/get" {
			_, _ = w.Write([]byte(`{"trackName":"专辑曲","artistName":"LR歌手","albumName":"正确专辑","plainLyrics":"没有时间轴"}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	t.Setenv("QUAVER_LRCLIB_API", srv.URL)

	lyric, err := fetchLrclibLyric(t.Context(), "专辑曲", "LR歌手", "正确专辑", 120)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if lyric != "" {
		t.Fatalf("纯文本没有时间轴，不应冒充可播放歌词：%q", lyric)
	}
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// LRCLIB 公开歌词库：/api/get 需 track_name + artist_name，/api/search 只需 track_name。
// 只收 syncedLyrics —— 纯文本没有时间轴，播放器的 LRC 解析器读不出行。
const lrclibMaxBytes = 2 << 20

var errLrclibNotFound = errors.New("lrclib: track not found")

type lrclibTrack struct {
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	SyncedLyrics string  `json:"syncedLyrics"`
	PlainLyrics  string  `json:"plainLyrics"`
}

func lrclibBaseURL() string {
	base := strings.TrimSpace(os.Getenv("QUAVER_LRCLIB_API"))
	if base == "" {
		base = "https://lrclib.net"
	}
	return strings.TrimRight(base, "/")
}

func lrclibRequest(ctx context.Context, pathWithQuery string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, lrclibBaseURL()+pathWithQuery, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Quaver/2.1 (https://github.com/team-quaver/quaver-music)")
		client := &http.Client{Timeout: 12 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt == 0 {
			wait := time.Second
			if sec, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && sec > 0 && sec <= 5 {
				wait = time.Duration(sec) * time.Second
			}
			resp.Body.Close()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, lrclibMaxBytes))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, errLrclibNotFound
		}
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("lrclib HTTP " + strconv.Itoa(resp.StatusCode))
		}
		return body, readErr
	}
	return nil, errors.New("lrclib: retry exhausted")
}

func lrclibScore(wantTitle, wantArtist, wantAlbum string, c lrclibTrack) (score float64, albumExact, secondary bool) {
	title := normalizeCloudText(c.TrackName)
	want := normalizeCloudText(wantTitle)
	if title == "" || want == "" {
		return 0, false, false
	}
	switch {
	case title == want:
		score = cloudScoreTitleExact
	case strings.Contains(title, want) || strings.Contains(want, title):
		score = cloudScoreTitleFuzzy
	default:
		return 0, false, false
	}
	artist := normalizeCloudText(wantArtist)
	gotArtist := normalizeCloudText(c.ArtistName)
	if artist != "" {
		if gotArtist == artist {
			score += cloudScoreArtistExact
			secondary = true
		} else if gotArtist != "" && (strings.Contains(gotArtist, artist) || strings.Contains(artist, gotArtist)) {
			score += cloudScoreArtistFuzzy
			secondary = true
		}
	}
	album := normalizeCloudText(wantAlbum)
	gotAlbum := normalizeCloudText(c.AlbumName)
	if album != "" && gotAlbum != "" {
		if gotAlbum == album {
			score += cloudScoreAlbumExact
			albumExact = true
			secondary = true
		} else if strings.Contains(gotAlbum, album) || strings.Contains(album, gotAlbum) {
			score += cloudScoreAlbumFuzzy
			secondary = true
		}
	}
	return score, albumExact, secondary
}

func lrclibSynced(c lrclibTrack) string {
	if c.Instrumental {
		return ""
	}
	return strings.TrimSpace(c.SyncedLyrics)
}

func pickLrclibTrack(cands []lrclibTrack, title, artist, album string) string {
	type scored struct {
		track      lrclibTrack
		score      float64
		albumExact bool
	}
	rows := make([]scored, 0, len(cands))
	for _, c := range cands {
		score, albumExact, secondary := lrclibScore(title, artist, album, c)
		if score >= 3 && secondary {
			rows = append(rows, scored{track: c, score: score, albumExact: albumExact})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].albumExact != rows[j].albumExact {
			return rows[i].albumExact
		}
		return rows[i].score > rows[j].score
	})
	for _, row := range rows {
		if lyric := lrclibSynced(row.track); lyric != "" {
			return lyric
		}
	}
	return ""
}

// fetchLrclibLyric 先走精确 /api/get（有时长与专辑参与判定），未命中再搜 /api/search。
// 未收录 / 网络失败都返回空歌词，不影响 QQ 刮削主流程。
func fetchLrclibLyric(ctx context.Context, title, artist, album string, duration int) (string, error) {
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	if title == "" || (artist == "" && album == "") {
		return "", nil
	}
	if artist != "" {
		q := url.Values{}
		q.Set("track_name", title)
		q.Set("artist_name", artist)
		if album != "" {
			q.Set("album_name", album)
		}
		if duration > 0 && duration <= 3600 {
			q.Set("duration", strconv.Itoa(duration))
		}
		if raw, err := lrclibRequest(ctx, "/api/get?"+q.Encode()); err == nil {
			var hit lrclibTrack
			if json.Unmarshal(raw, &hit) == nil {
				if score, _, secondary := lrclibScore(title, artist, album, hit); score >= 3 && secondary {
					if lyric := lrclibSynced(hit); lyric != "" {
						return lyric, nil
					}
				}
			}
		} else if !errors.Is(err, errLrclibNotFound) {
			return "", err
		}
	}
	q := url.Values{}
	q.Set("track_name", title)
	if artist != "" {
		q.Set("artist_name", artist)
	}
	if album != "" {
		q.Set("album_name", album)
	}
	raw, err := lrclibRequest(ctx, "/api/search?"+q.Encode())
	if err != nil {
		return "", err
	}
	var rows []lrclibTrack
	if err := json.Unmarshal(raw, &rows); err != nil {
		return "", err
	}
	return pickLrclibTrack(rows, title, artist, album), nil
}

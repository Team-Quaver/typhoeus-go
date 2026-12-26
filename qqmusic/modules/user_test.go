package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

type followedSingersCapture struct {
	calls   int
	body    []byte
	rawURL  string
	cookie  string
	referer string
	comm    map[string]any
	module  string
	method  string
	param   map[string]any
	dataRaw string
}

func (c *followedSingersCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls++
	c.rawURL = r.URL.String()
	c.cookie = r.Header.Get("Cookie")
	c.referer = r.Header.Get("Referer")
	c.body, _ = io.ReadAll(r.Body)
	var payload struct {
		Comm map[string]any `json:"comm"`
		Req0 struct {
			Module string         `json:"module"`
			Method string         `json:"method"`
			Param  map[string]any `json:"param"`
		} `json:"req_0"`
	}
	if err := json.Unmarshal(c.body, &payload); err != nil {
		return nil, err
	}
	c.comm, c.module, c.method, c.param = payload.Comm, payload.Req0.Module, payload.Req0.Method, payload.Req0.Param
	respBody := `{"code":0,"req_0":{"code":0,"data":` + c.dataRaw + `}}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(respBody)),
	}, nil
}

func TestGetFollowedSingersParamPlatformAndSign(t *testing.T) {
	const euin = "euinPassed0001"
	const dataRaw = `{"List":[{"MID":"singerMid0000001","Name":"合成歌手","AvatarUrl":"http://pic.example/1.jpg"}],"HasMore":true}`
	cases := []struct {
		name             string
		page, num        int
		wantFrom, wantSz float64
	}{
		{"page1_num20", 1, 20, 0, 20},
		{"page3_num50", 3, 50, 100, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := &followedSingersCapture{dataRaw: dataRaw}
			cred := &qqmusic.Credential{MusicID: 123, StrMusicID: "123", EncryptUin: "euinSelfOther", MusicKey: "KEY", LoginType: 2}
			cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: cap}))
			if err != nil {
				t.Fatal(err)
			}
			m := NewUserModule(cl)
			raw, err := m.GetFollowedSingers(euin, tc.page, tc.num)
			if err != nil {
				t.Fatalf("GetFollowedSingers err=%v", err)
			}
			if cap.calls != 1 {
				t.Fatalf("upstream calls = %d, want 1", cap.calls)
			}
			if cap.module != "music.concern.RelationList" || cap.method != "GetFollowSingerList" {
				t.Fatalf("wrong cgi: %s.%s", cap.module, cap.method)
			}
			if cap.param["HostUin"] != euin || cap.param["From"] != tc.wantFrom || cap.param["Size"] != tc.wantSz {
				t.Fatalf("param = %v, want HostUin=%s From=%v Size=%v", cap.param, euin, tc.wantFrom, tc.wantSz)
			}
			if cap.comm["ct"] != "19" || cap.comm["cv"] != "2201" {
				t.Fatalf("desktop comm ct/cv = %v/%v", cap.comm["ct"], cap.comm["cv"])
			}
			u, err := url.Parse(cap.rawURL)
			if err != nil {
				t.Fatal(err)
			}
			if u.Path != "/cgi-bin/musics.fcg" || !strings.Contains(cap.rawURL, "sign=") {
				t.Fatalf("signed request must go to musics.fcg with sign=: %s", cap.rawURL)
			}
			if got := u.Query().Get("sign"); got == "" || got != qqmusic.ZzcSign(cap.body) {
				t.Fatalf("sign=%q, want zzc signature of payload %q", got, qqmusic.ZzcSign(cap.body))
			}
			if !strings.Contains(cap.cookie, "qm_keyst=KEY") {
				t.Fatalf("desktop request must carry credential cookies: %q", cap.cookie)
			}
			if cap.referer != "https://y.qq.com/portal/player.html" {
				t.Fatalf("Referer = %q, want https://y.qq.com/portal/player.html", cap.referer)
			}
			if string(raw) != dataRaw {
				t.Fatalf("data must pass through unchanged: got %s want %s", string(raw), dataRaw)
			}
		})
	}
}

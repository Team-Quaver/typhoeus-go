package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/team-quaver/typhoeus-go/qqmusic"
	"github.com/team-quaver/typhoeus-go/qqmusic/modules"
)

type followedSingersRouteCapture struct {
	calls   int
	params  []map[string]any
	dataRaw string
}

func (c *followedSingersRouteCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	var payload struct {
		Req0 struct {
			Param map[string]any `json:"param"`
		} `json:"req_0"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	c.calls++
	c.params = append(c.params, payload.Req0.Param)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"code":0,"req_0":{"code":0,"data":` + c.dataRaw + `}}`)),
	}, nil
}

func newFollowedSingersApp(t *testing.T, cred *qqmusic.Credential, dataRaw string) (*App, *followedSingersRouteCapture) {
	t.Helper()
	capture := &followedSingersRouteCapture{dataRaw: dataRaw}
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: capture}))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{mode: ModeMemory, cred: cred, cl: cl}
	return &App{session: sess, user: modules.NewUserModule(cl)}, capture
}

func followedSingersCred() *qqmusic.Credential {
	return &qqmusic.Credential{
		MusicID: 123, StrMusicID: "123", EncryptUin: "euinSelf123", MusicKey: "KEY", LoginType: 2,
		MusicKeyCreateAt: time.Now().Unix(), KeyExpiresIn: 3600,
	}
}

func getFollowedSingers(t *testing.T, app *App, target string) (int, map[string]any, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env.Data, rec.Body.Bytes()
}

// TestUserFollowedSingersRouteNormalize 路由成功，List/HasMore 归一化为 singers/hasmore；
// 缺 mid/name 或空白的条目跳过，同页重复 mid 去重，pic 原样透传不改协议。
func TestUserFollowedSingersRouteNormalize(t *testing.T) {
	dataRaw := `{"List":[` +
		`{"MID":"sMid001","Name":"歌手甲","AvatarUrl":"http://pic.example/1.jpg"},` +
		`{"MID":"sMid002","Name":"歌手乙","AvatarUrl":"https://pic.example/2.jpg"},` +
		`{"MID":"sMid001","Name":"重复歌手","AvatarUrl":"https://pic.example/dup.jpg"},` +
		`{"Name":"缺mid","AvatarUrl":"https://pic.example/x.jpg"},` +
		`{"MID":"sMid003","AvatarUrl":"https://pic.example/x.jpg"},` +
		`{"MID":"   ","Name":"空白mid","AvatarUrl":"x"},` +
		`{"MID":"sMid004","Name":"  ","AvatarUrl":"x"}` +
		`],"HasMore":true}`
	cred := followedSingersCred()
	app, capture := newFollowedSingersApp(t, cred, dataRaw)
	status, data, body := getFollowedSingers(t, app, "/user/followed-singers")
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	singers, ok := data["singers"].([]any)
	if !ok || len(singers) != 2 {
		t.Fatalf("singers = %v, want 2 items", data["singers"])
	}
	s0 := singers[0].(map[string]any)
	if s0["mid"] != "sMid001" || s0["name"] != "歌手甲" || s0["pic"] != "http://pic.example/1.jpg" {
		t.Fatalf("singers[0] = %v", s0)
	}
	s1 := singers[1].(map[string]any)
	if s1["mid"] != "sMid002" || s1["name"] != "歌手乙" {
		t.Fatalf("singers[1] = %v", s1)
	}
	if data["hasmore"] != true {
		t.Fatalf("hasmore = %v, want true", data["hasmore"])
	}
	if capture.calls != 1 {
		t.Fatalf("upstream calls = %d, want 1", capture.calls)
	}
	p := capture.params[0]
	if p["HostUin"] != cred.EncryptUin || p["From"] != float64(0) || p["Size"] != float64(20) {
		t.Fatalf("upstream param = %v", p)
	}
}

// TestUserFollowedSingersEmptyList List 为空或缺失时 singers 必须是 [] 而非 null。
func TestUserFollowedSingersEmptyList(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dataRaw string
		hasMore bool
	}{
		{"empty", `{"List":[],"HasMore":false}`, false},
		{"missing_list", `{}`, false},
		{"empty_hasmore_true", `{"List":[],"HasMore":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := newFollowedSingersApp(t, followedSingersCred(), tc.dataRaw)
			status, data, body := getFollowedSingers(t, app, "/user/followed-singers")
			if status != http.StatusOK {
				t.Fatalf("status=%d body=%s", status, body)
			}
			if !strings.Contains(string(body), `"singers":[]`) {
				t.Fatalf("singers must serialize as []: %s", string(body))
			}
			if s, ok := data["singers"].([]any); !ok || s == nil || len(s) != 0 {
				t.Fatalf("singers = %#v, want non-nil empty slice", data["singers"])
			}
			if data["hasmore"] != tc.hasMore {
				t.Fatalf("hasmore = %v, want %v", data["hasmore"], tc.hasMore)
			}
		})
	}
}

// TestUserFollowedSingersPaginationClamp page/num 越界在调上游前收敛。
func TestUserFollowedSingersPaginationClamp(t *testing.T) {
	cases := []struct {
		target           string
		wantFrom, wantSz float64
	}{
		{"/user/followed-singers?page=0&num=500", 0, 100},
		{"/user/followed-singers?page=-2&num=0", 0, 20},
	}
	for _, tc := range cases {
		app, capture := newFollowedSingersApp(t, followedSingersCred(), `{"List":[],"HasMore":false}`)
		status, _, body := getFollowedSingers(t, app, tc.target)
		if status != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.target, status, body)
		}
		if capture.calls != 1 {
			t.Fatalf("upstream calls = %d, want 1", capture.calls)
		}
		p := capture.params[0]
		if p["From"] != tc.wantFrom || p["Size"] != tc.wantSz {
			t.Fatalf("%s upstream param = %v, want From=%v Size=%v", tc.target, p, tc.wantFrom, tc.wantSz)
		}
	}
}

// TestUserFollowedSingersRequiresLogin 未登录 → 401 且上游零调用。
func TestUserFollowedSingersRequiresLogin(t *testing.T) {
	app, capture := newFollowedSingersApp(t, &qqmusic.Credential{}, `{"List":[],"HasMore":false}`)
	status, _, _ := getFollowedSingers(t, app, "/user/followed-singers")
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", status)
	}
	if capture.calls != 0 {
		t.Fatalf("unauthenticated requests must not call upstream, got %d calls", capture.calls)
	}
}

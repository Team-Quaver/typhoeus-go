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

type createCapture struct {
	method string
	param  map[string]any
	calls  int
}

func (c *createCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	var payload struct {
		Req0 struct {
			Module string         `json:"module"`
			Method string         `json:"method"`
			Param  map[string]any `json:"param"`
		} `json:"req_0"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	reply := func(s string) *http.Response {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(s))}
	}
	if payload.Req0.Module == "music.getSession.session" {
		return reply(`{"code":0,"req_0":{"code":0,"data":{"session":{"uid":123,"sid":"stub"}}}}`), nil
	}
	c.calls++
	c.method, c.param = payload.Req0.Method, payload.Req0.Param
	return reply(`{"code":0,"req_0":{"code":0,"data":{"retCode":0,"result":{"tid":77,"dirId":9,"dirName":"我的新歌单"}}}}`), nil
}

func newCreateApp(t *testing.T) (*App, *createCapture) {
	t.Helper()
	cred := &qqmusic.Credential{MusicID: 123, MusicKey: "KEY", LoginType: 2,
		MusicKeyCreateAt: time.Now().Unix(), KeyExpiresIn: 3600}
	capture := &createCapture{}
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: capture}))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{mode: ModeMemory, cred: cred, cl: cl}
	return &App{session: sess, songlist: modules.NewSonglistModule(cl)}, capture
}

// TestSonglistCreateRoute 新建歌单走 POST /songlist/create，上游 result.tid /
// result.dirId / result.dirName 归一成客户端用的 ok/id/dirid/name。
func TestSonglistCreateRoute(t *testing.T) {
	app, capture := newCreateApp(t)
	req := httptest.NewRequest("POST", "/songlist/create", strings.NewReader(`{"name":"我的新歌单"}`))
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			OK    bool   `json:"ok"`
			ID    int64  `json:"id"`
			DirID int64  `json:"dirid"`
			Name  string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != 0 || !env.Data.OK || env.Data.ID != 77 || env.Data.DirID != 9 || env.Data.Name != "我的新歌单" {
		t.Fatalf("envelope = %s", rec.Body.String())
	}
	if capture.method != "AddPlaylist" || capture.param["dirName"] != "我的新歌单" {
		t.Fatalf("cgi = %s param = %v", capture.method, capture.param)
	}
}

// TestSonglistCreateRejectsEmptyName 空名字在门口拦下，不发上游。
func TestSonglistCreateRejectsEmptyName(t *testing.T) {
	app, capture := newCreateApp(t)
	req := httptest.NewRequest("POST", "/songlist/create", strings.NewReader(`{"name":"   "}`))
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if capture.calls != 0 {
		t.Fatalf("upstream got %d calls", capture.calls)
	}
}

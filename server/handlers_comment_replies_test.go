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

type commentCapture struct {
	param map[string]any
}

func (c *commentCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	var payload struct {
		Req0 struct {
			Module string         `json:"module"`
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
	c.param = payload.Req0.Param
	return reply(`{"code":0,"req_0":{"code":0,"data":{"CommentList":{"Comments":[],"HasMore":0,"Total":0}}}}`), nil
}

func newCommentApp(t *testing.T) (*App, *commentCapture) {
	t.Helper()
	cred := &qqmusic.Credential{MusicID: 123, MusicKey: "KEY", LoginType: 2,
		MusicKeyCreateAt: time.Now().Unix(), KeyExpiresIn: 3600}
	capture := &commentCapture{}
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: capture}))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{mode: ModeMemory, cred: cred, cl: cl}
	return &App{session: sess, comment: modules.NewCommentModule(cl)}, capture
}

// TestCommentRepliesParamAliases 根评论 id 同时接受 root_cm_id（quaver）与
// cm_id（quaver-astra），最终都透传成上游的 RootCmId。
func TestCommentRepliesParamAliases(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"root_cm_id", "root_cm_id=1%21root%2A%2A"},
		{"cm_id", "cm_id=1%21root%2A%2A"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture := newCommentApp(t)
			req := httptest.NewRequest("GET", "/comment/replies?"+tc.query+"&page=2&num=10", nil)
			rec := httptest.NewRecorder()
			app.Routes().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if got := capture.param["RootCmId"]; got != "1!root**" {
				t.Fatalf("RootCmId = %v", got)
			}
		})
	}
}

// TestCommentRepliesRequiresRootID 两种叫法都缺时仍按 400 拒绝。
func TestCommentRepliesRequiresRootID(t *testing.T) {
	app, _ := newCommentApp(t)
	req := httptest.NewRequest("GET", "/comment/replies?page=1&num=10", nil)
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

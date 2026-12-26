package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/team-quaver/typhoeus-go/qqmusic"
	"github.com/team-quaver/typhoeus-go/qqmusic/modules"
)

type singerFollowRouteCapture struct {
	calls     int
	module    string
	method    string
	operTypes []float64
	dataRaw   string
}

func (c *singerFollowRouteCapture) RoundTrip(r *http.Request) (*http.Response, error) {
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
	c.calls++
	c.module, c.method = payload.Req0.Module, payload.Req0.Method
	if op, ok := payload.Req0.Param["opertype"].(float64); ok {
		c.operTypes = append(c.operTypes, op)
	}
	dataRaw := c.dataRaw
	if dataRaw == "" {
		dataRaw = `{"code":0}`
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"code":0,"req_0":{"code":0,"data":` + dataRaw + `}}`)),
	}, nil
}

func newSingerFollowApp(t *testing.T, cred *qqmusic.Credential) (*App, *singerFollowRouteCapture) {
	t.Helper()
	capture := &singerFollowRouteCapture{}
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: capture}))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{mode: ModeMemory, cred: cred, cl: cl}
	return &App{session: sess, singer: modules.NewSingerModule(cl)}, capture
}

func loggedInSingerCred() *qqmusic.Credential {
	return &qqmusic.Credential{
		MusicID: 123, MusicKey: "KEY", LoginType: 2,
		MusicKeyCreateAt: time.Now().Unix(), KeyExpiresIn: 3600,
	}
}

// TestSingerFollowRoutes POST 关注 / DELETE 取消关注各成功一次，上游 opertype 分别为 0 / 1。
func TestSingerFollowRoutes(t *testing.T) {
	app, capture := newSingerFollowApp(t, loggedInSingerCred())
	for _, tc := range []struct {
		method   string
		wantOper float64
	}{
		{http.MethodPost, 0},
		{http.MethodDelete, 1},
	} {
		req := httptest.NewRequest(tc.method, "/singer/singerMid0000001/follow", nil)
		rec := httptest.NewRecorder()
		app.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.method, rec.Code, rec.Body.String())
		}
		var env struct {
			Code int `json:"code"`
			Data struct {
				OK bool `json:"ok"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Code != 0 || !env.Data.OK {
			t.Fatalf("%s envelope = %s", tc.method, rec.Body.String())
		}
	}
	if capture.calls != 2 {
		t.Fatalf("upstream calls = %d, want 2", capture.calls)
	}
	if capture.module != "Concern.ConcernSystemServer" || capture.method != "cgi_concern_user_v2" {
		t.Fatalf("cgi = %s.%s", capture.module, capture.method)
	}
	if len(capture.operTypes) != 2 || capture.operTypes[0] != 0 || capture.operTypes[1] != 1 {
		t.Fatalf("opertypes = %v, want [0 1]", capture.operTypes)
	}
}

// TestSingerFollowEmptyMid422 mid 去空白后为空 → 422，且不发上游。
func TestSingerFollowEmptyMid422(t *testing.T) {
	app, capture := newSingerFollowApp(t, loggedInSingerCred())
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		for _, target := range []string{"/singer/%20/follow", "/singer/%09%20/follow"} {
			req := httptest.NewRequest(method, target, nil)
			rec := httptest.NewRecorder()
			app.Routes().ServeHTTP(rec, req)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("%s %s status=%d body=%s", method, target, rec.Code, rec.Body.String())
			}
			var env struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Code != -1 {
				t.Fatalf("%s %s body=%s", method, target, rec.Body.String())
			}
		}
	}
	if capture.calls != 0 {
		t.Fatalf("empty mid must not call upstream, got %d calls", capture.calls)
	}
}

// TestSingerFollowRequiresLogin 未登录 → 401，且不发上游。
func TestSingerFollowRequiresLogin(t *testing.T) {
	app, capture := newSingerFollowApp(t, &qqmusic.Credential{})
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		req := httptest.NewRequest(method, "/singer/singerMid0000001/follow", nil)
		rec := httptest.NewRecorder()
		app.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	if capture.calls != 0 {
		t.Fatalf("unauthenticated requests must not call upstream, got %d calls", capture.calls)
	}
}

// TestSingerFollowBusinessCode400 上游 data.code 非 0 → HTTP 400 且信封 code=-1，err 不被重试。
func TestSingerFollowBusinessCode400(t *testing.T) {
	const bizCode = 12345
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		app, capture := newSingerFollowApp(t, loggedInSingerCred())
		capture.dataRaw = `{"code":` + strconv.Itoa(bizCode) + `}`
		req := httptest.NewRequest(method, "/singer/singerMid0000001/follow", nil)
		rec := httptest.NewRecorder()
		app.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s, want 400", method, rec.Code, rec.Body.String())
		}
		var env struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Code != -1 || !strings.Contains(env.Msg, strconv.Itoa(bizCode)) {
			t.Fatalf("%s envelope = %s, want code=-1 and msg containing %d", method, rec.Body.String(), bizCode)
		}
		if capture.calls != 1 {
			t.Fatalf("%s upstream calls = %d, want 1 (no retry)", method, capture.calls)
		}
	}
}

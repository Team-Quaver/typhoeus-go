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

type renameReply struct {
	data       string
	subCode    int
	httpStatus int
}

type renameCall struct {
	module string
	method string
	param  map[string]any
}

type renameCapture struct {
	calls   []renameCall
	replies map[string][]renameReply
	used    map[string]int
}

func (c *renameCapture) next(method string) renameReply {
	list := c.replies[method]
	if len(list) == 0 {
		return renameReply{data: "{}"}
	}
	idx := c.used[method]
	c.used[method] = idx + 1
	if idx >= len(list) {
		idx = len(list) - 1
	}
	return list[idx]
}

func (c *renameCapture) RoundTrip(r *http.Request) (*http.Response, error) {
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
	reply := func(status int, s string) *http.Response {
		return &http.Response{StatusCode: status, Status: http.StatusText(status),
			Header: make(http.Header), Body: io.NopCloser(strings.NewReader(s))}
	}
	if payload.Req0.Module == "music.getSession.session" {
		return reply(200, `{"code":0,"req_0":{"code":0,"data":{"session":{"uid":123,"sid":"stub"}}}}`), nil
	}
	// qimei 等非 CGI 探测（请求体没有 req_0）不算业务调用。
	if payload.Req0.Module == "" || payload.Req0.Method == "" {
		return reply(200, `{"code":0,"req_0":{"code":0,"data":{}}}`), nil
	}
	c.calls = append(c.calls, renameCall{
		module: payload.Req0.Module, method: payload.Req0.Method, param: payload.Req0.Param,
	})
	next := c.next(payload.Req0.Method)
	if next.httpStatus >= 400 {
		return reply(next.httpStatus, "fixture-private-error-page"), nil
	}
	if next.subCode != 0 {
		code, _ := json.Marshal(next.subCode)
		return reply(200, `{"code":0,"req_0":{"code":`+string(code)+`,"data":{}}}`), nil
	}
	data := next.data
	if data == "" {
		data = "{}"
	}
	return reply(200, `{"code":0,"req_0":{"code":0,"data":`+data+`}}`), nil
}

func (c *renameCapture) methods() []string {
	out := make([]string, 0, len(c.calls))
	for _, call := range c.calls {
		out = append(out, call.method)
	}
	return out
}

func (c *renameCapture) countMethod(method string) int {
	n := 0
	for _, call := range c.calls {
		if call.method == method {
			n++
		}
	}
	return n
}

func (c *renameCapture) lastCall(method string) renameCall {
	for i := len(c.calls) - 1; i >= 0; i-- {
		if c.calls[i].method == method {
			return c.calls[i]
		}
	}
	return renameCall{}
}

func renameJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func defaultEditInfo() map[string]any {
	return map[string]any{
		"dirid":   11,
		"title":   "原名称",
		"desc":    "非空描述",
		"picurl":  "https://image.invalid/fixture?imageView2/4/w/300/h/300",
		"picurl2": "",
		"tag": []any{
			map[string]any{"id": 7, "name": "标签甲"},
			map[string]any{"id": 8, "name": "标签乙"},
		},
		"dir_show": 2,
	}
}

func withEditInfo(edit map[string]any, key string, value any) map[string]any {
	out := map[string]any{}
	for k, v := range edit {
		out[k] = v
	}
	if value == nil {
		delete(out, key)
	} else {
		out[key] = value
	}
	return out
}

func defaultRenameCapture() *renameCapture {
	before := defaultEditInfo()
	after := withEditInfo(before, "title", "新名称")
	return &renameCapture{
		replies: map[string][]renameReply{
			"GetPlaylistByUin": {{
				data: renameJSON(map[string]any{"v_playlist": []any{
					map[string]any{"tid": 70001, "dirId": 11, "dirName": "原名称"},
				}}),
			}},
			"uniform_get_Dissinfo": {{
				data: renameJSON(map[string]any{"dirinfo": before}),
			}, {
				data: renameJSON(map[string]any{"dirinfo": after}),
			}},
			"EditPlaylist": {{
				data: renameJSON(map[string]any{
					"retCode": 0,
					"result":  map[string]any{"dirId": 11, "tid": 70001, "dirName": "fixture-garbled"},
				}),
			}},
		},
		used: map[string]int{},
	}
}

func newRenameApp(t *testing.T, loggedIn bool, capture *renameCapture) *App {
	t.Helper()
	cred := &qqmusic.Credential{}
	if loggedIn {
		cred = &qqmusic.Credential{MusicID: 123, MusicKey: "KEY", LoginType: 2,
			MusicKeyCreateAt: time.Now().Unix(), KeyExpiresIn: 3600}
	}
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: capture}))
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{mode: ModeMemory, cred: cred, cl: cl}
	return &App{session: sess, songlist: modules.NewSonglistModule(cl)}
}

func callRenameRoute(t *testing.T, app *App, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/songlist/rename", strings.NewReader(body))
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	return rec
}

// TestSonglistRenameRoute 重命名走完整四步：清单核对 → 精确读现值 → EditPlaylist 原样
// 回送其他设置 → 写后读回校验；成功 data 带 ok/tid/dirid/name/verified。
func TestSonglistRenameRoute(t *testing.T) {
	capture := defaultRenameCapture()
	app := newRenameApp(t, true, capture)
	rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			OK       bool   `json:"ok"`
			Tid      int64  `json:"tid"`
			DirID    int64  `json:"dirid"`
			Name     string `json:"name"`
			Verified bool   `json:"verified"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != 0 || !env.Data.OK || env.Data.Tid != 70001 || env.Data.DirID != 11 ||
		env.Data.Name != "新名称" || !env.Data.Verified {
		t.Fatalf("envelope = %s", rec.Body.String())
	}
	wantMethods := []string{"GetPlaylistByUin", "uniform_get_Dissinfo", "EditPlaylist", "uniform_get_Dissinfo"}
	gotMethods := capture.methods()
	if strings.Join(gotMethods, ",") != strings.Join(wantMethods, ",") {
		t.Fatalf("methods = %v want %v", gotMethods, wantMethods)
	}
	if capture.calls[0].module != "music.musicasset.PlaylistBaseRead" ||
		capture.calls[0].param["uin"] != "123" {
		t.Fatalf("GetPlaylistByUin = %+v", capture.calls[0])
	}
	read := capture.calls[1]
	if read.module != "music.srfDissInfo.aiDissInfo" {
		t.Fatalf("read module = %s", read.module)
	}
	wantReadParam := map[string]any{"dirid": float64(11), "optype": float64(3), "tag": float64(1), "userinfo": float64(0), "pic_dpi": float64(300)}
	if len(read.param) != len(wantReadParam) {
		t.Fatalf("read param = %v", read.param)
	}
	for k, v := range wantReadParam {
		if read.param[k] != v {
			t.Fatalf("read param[%s] = %v want %v", k, read.param[k], v)
		}
	}
	write := capture.calls[2]
	if write.module != "music.musicasset.PlaylistBaseWrite" {
		t.Fatalf("write module = %s", write.module)
	}
	wantWriteParam := map[string]any{
		"dirId":         float64(11),
		"mask":          float64(95),
		"dirNewName":    "新名称",
		"dirNewDesc":    "非空描述",
		"dirNewPicUrl":  "https://image.invalid/fixture?imageView2/4/w/300/h/300",
		"dirNewPicUrl2": "",
		"dirNewtaglist": "7,8",
		"dirShow":       float64(2),
	}
	if len(write.param) != len(wantWriteParam) {
		t.Fatalf("write param = %v", write.param)
	}
	for k, v := range wantWriteParam {
		if write.param[k] != v {
			t.Fatalf("write param[%s] = %v want %v", k, write.param[k], v)
		}
	}
	if capture.calls[3].method != "uniform_get_Dissinfo" || capture.calls[3].param["dirid"] != float64(11) {
		t.Fatalf("second read = %+v", capture.calls[3])
	}
}

// TestSonglistRenamePublicPreservesSettings 公开歌单保持 dir_show=1，空描述/首页图/标签原样回送。
func TestSonglistRenamePublicPreservesSettings(t *testing.T) {
	capture := defaultRenameCapture()
	before := map[string]any{
		"dirid": 11, "title": "原名称", "desc": "", "picurl": "", "picurl2": "",
		"tag": []any{}, "dir_show": 1,
	}
	after := withEditInfo(before, "title", "新名称")
	capture.replies["uniform_get_Dissinfo"] = []renameReply{
		{data: renameJSON(map[string]any{"dirinfo": before})},
		{data: renameJSON(map[string]any{"dirinfo": after})},
	}
	app := newRenameApp(t, true, capture)
	rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	param := capture.lastCall("EditPlaylist").param
	for _, key := range []string{"dirNewDesc", "dirNewPicUrl", "dirNewPicUrl2", "dirNewtaglist"} {
		if param[key] != "" {
			t.Fatalf("%s = %v want empty", key, param[key])
		}
	}
	if param["dirShow"] != float64(1) {
		t.Fatalf("dirShow = %v want 1", param["dirShow"])
	}
}

// TestSonglistRenameAcceptsNumericStringTid tid 兼容正整数数字字符串（同参考实现）。
func TestSonglistRenameAcceptsNumericStringTid(t *testing.T) {
	capture := defaultRenameCapture()
	app := newRenameApp(t, true, capture)
	rec := callRenameRoute(t, app, `{"tid":"70001","name":"新名称"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if capture.countMethod("EditPlaylist") != 1 {
		t.Fatalf("methods = %v", capture.methods())
	}
}

// TestSonglistRenameRequiresLoginAndPost 缺会话 401、GET 405，均不读不写。
func TestSonglistRenameRequiresLoginAndPost(t *testing.T) {
	capture := defaultRenameCapture()
	app := newRenameApp(t, false, capture)
	rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing session status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(capture.calls) != 0 {
		t.Fatalf("missing session reached upstream: %v", capture.methods())
	}

	app = newRenameApp(t, true, capture)
	req := httptest.NewRequest("GET", "/songlist/rename", nil)
	getRec := httptest.NewRecorder()
	app.Routes().ServeHTTP(getRec, req)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	if len(capture.calls) != 0 {
		t.Fatalf("GET reached upstream: %v", capture.methods())
	}
}

// TestSonglistRenameValidatesInput 输入仅允许 tid 与有效名称；非法输入在门口拦下，不发上游。
func TestSonglistRenameValidatesInput(t *testing.T) {
	cases := []string{
		`{"tid":70001,"name":""}`,
		`{"tid":70001,"name":"   "}`,
		`{"tid":70001,"name":"` + strings.Repeat("a", 21) + `"}`,
		`{"tid":70001,"name":"a\u0001b"}`,
		`{"tid":0,"name":"新名称"}`,
		`{"tid":70001,"name":123}`,
		`{"tid":70001,"name":"新名称","desc":"修改"}`,
		`{"tid":70001,"name":"新名称","dirShow":1}`,
		`{"name":"新名称"}`,
		`{"tid":70001}`,
		`[]`,
	}
	for _, body := range cases {
		capture := defaultRenameCapture()
		app := newRenameApp(t, true, capture)
		rec := callRenameRoute(t, app, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d body=%s", body, rec.Code, rec.Body.String())
		}
		if len(capture.calls) != 0 {
			t.Fatalf("body=%s reached upstream: %v", body, capture.methods())
		}
	}
}

// TestSonglistRenameOnlyOwnOrdinaryPlaylists 只改自己的普通自建歌单：缺项/受保护目录/
// 非普通类型/非本人 uin/重复 tid 都在写前拒绝。
func TestSonglistRenameOnlyOwnOrdinaryPlaylists(t *testing.T) {
	owned := map[string]any{"tid": 70001, "dirId": 11, "dirName": "原名称"}
	cases := []struct {
		name  string
		owned map[string]any
	}{
		{"dirId201", withEditInfo(owned, "dirId", 201)},
		{"dirType2", withEditInfo(owned, "dirType", 2)},
		{"foreignUin", withEditInfo(owned, "uin", "99999")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := defaultRenameCapture()
			capture.replies["GetPlaylistByUin"] = []renameReply{{
				data: renameJSON(map[string]any{"v_playlist": []any{tc.owned}}),
			}}
			app := newRenameApp(t, true, capture)
			rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if capture.countMethod("EditPlaylist") != 0 {
				t.Fatalf("write attempted: %v", capture.methods())
			}
		})
	}

	for _, tc := range []struct {
		name  string
		lists []any
	}{
		{"empty", []any{}},
		{"duplicate", []any{owned, owned}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := defaultRenameCapture()
			capture.replies["GetPlaylistByUin"] = []renameReply{{
				data: renameJSON(map[string]any{"v_playlist": tc.lists}),
			}}
			app := newRenameApp(t, true, capture)
			rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if capture.countMethod("EditPlaylist") != 0 {
				t.Fatalf("write attempted: %v", capture.methods())
			}
		})
	}

	t.Run("missingListField", func(t *testing.T) {
		capture := defaultRenameCapture()
		capture.replies["GetPlaylistByUin"] = []renameReply{{data: `{}`}}
		app := newRenameApp(t, true, capture)
		rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if capture.countMethod("EditPlaylist") != 0 {
			t.Fatalf("write attempted: %v", capture.methods())
		}
	})
}

// TestSonglistRenameRejectsUnreadableEditValues 现值不完整/形状不符/第二封面非空时不写入，
// 更不能把隐私默认改成公开。
func TestSonglistRenameRejectsUnreadableEditValues(t *testing.T) {
	before := defaultEditInfo()
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"dirShow0", func(m map[string]any) { m["dir_show"] = 0 }},
		{"dirShow3", func(m map[string]any) { m["dir_show"] = 3 }},
		{"dirShowMissing", func(m map[string]any) { delete(m, "dir_show") }},
		{"descMissing", func(m map[string]any) { delete(m, "desc") }},
		{"picurlNull", func(m map[string]any) { m["picurl"] = nil }},
		{"tagString", func(m map[string]any) { m["tag"] = "7,8" }},
		{"tagIDString", func(m map[string]any) { m["tag"] = []any{map[string]any{"id": "7", "name": "标签"}} }},
		{"diridMismatch", func(m map[string]any) { m["dirid"] = 12 }},
		{"picurl2NonEmpty", func(m map[string]any) { m["picurl2"] = "https://image.invalid/unverified-secondary" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := withEditInfo(before, "_noop", nil)
			tc.mutate(info)
			capture := defaultRenameCapture()
			capture.replies["uniform_get_Dissinfo"] = []renameReply{{
				data: renameJSON(map[string]any{"dirinfo": info}),
			}}
			app := newRenameApp(t, true, capture)
			rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if capture.countMethod("EditPlaylist") != 0 {
				t.Fatalf("write attempted: %v", capture.methods())
			}
			var env map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &env)
			if env["writeAttempted"] == true {
				t.Fatalf("writeAttempted should be absent before write: %s", rec.Body.String())
			}
		})
	}
}

// TestSonglistRenameVerifiesAfterWrite 写后名称或其他设置不一致/读回异常都明确未确认，
// 只发一次 EditPlaylist，不回滚或重试。
func TestSonglistRenameVerifiesAfterWrite(t *testing.T) {
	before := defaultEditInfo()
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"titleNotChanged", func(m map[string]any) { m["title"] = "其他名称" }},
		{"descChanged", func(m map[string]any) { m["desc"] = "被修改" }},
		{"picurlChanged", func(m map[string]any) { m["picurl"] = "https://image.invalid/fixture" }},
		{"tagCleared", func(m map[string]any) { m["tag"] = []any{} }},
		{"dirShowChanged", func(m map[string]any) { m["dir_show"] = 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			after := withEditInfo(before, "title", "新名称")
			tc.mutate(after)
			capture := defaultRenameCapture()
			capture.replies["uniform_get_Dissinfo"] = []renameReply{
				{data: renameJSON(map[string]any{"dirinfo": before})},
				{data: renameJSON(map[string]any{"dirinfo": after})},
			}
			app := newRenameApp(t, true, capture)
			rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var env map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if env["retryable"] != false || env["writeAttempted"] != true ||
				env["verification"] != "unconfirmed" || env["tid"] != float64(70001) ||
				env["dirId"] != float64(11) {
				t.Fatalf("body = %s", rec.Body.String())
			}
			if env["verified"] != nil {
				t.Fatalf("unconfirmed response must not claim verified: %s", rec.Body.String())
			}
			if capture.countMethod("EditPlaylist") != 1 {
				t.Fatalf("EditPlaylist calls = %d", capture.countMethod("EditPlaylist"))
			}
		})
	}

	t.Run("afterReadMalformed", func(t *testing.T) {
		capture := defaultRenameCapture()
		capture.replies["uniform_get_Dissinfo"] = []renameReply{
			{data: renameJSON(map[string]any{"dirinfo": before})},
			{data: `{}`},
		}
		app := newRenameApp(t, true, capture)
		rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env["writeAttempted"] != true || env["verification"] != "unconfirmed" {
			t.Fatalf("body = %s", rec.Body.String())
		}
		if capture.countMethod("EditPlaylist") != 1 {
			t.Fatalf("EditPlaylist calls = %d", capture.countMethod("EditPlaylist"))
		}
	})
}

// TestSonglistRenameHTTP503DoesNotRetry 写接口 HTTP 503 只送一次，回包不能要求重试写入。
func TestSonglistRenameHTTP503DoesNotRetry(t *testing.T) {
	capture := defaultRenameCapture()
	capture.replies["EditPlaylist"] = []renameReply{{httpStatus: http.StatusServiceUnavailable}}
	app := newRenameApp(t, true, capture)
	rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env["retryable"] != false || env["writeAttempted"] != true || env["verification"] != "unconfirmed" {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if capture.countMethod("EditPlaylist") != 1 {
		t.Fatalf("EditPlaylist calls = %d", capture.countMethod("EditPlaylist"))
	}
	if strings.Contains(rec.Body.String(), "fixture-private-error-page") {
		t.Fatalf("upstream error page leaked: %s", rec.Body.String())
	}
}

// TestSonglistRenameWrongWriteTargetFails 上游 retCode=0 但返回其他目录/其他 tid 仍失败。
func TestSonglistRenameWrongWriteTargetFails(t *testing.T) {
	for _, result := range []map[string]any{
		{"dirId": 12, "tid": 70001},
		{"dirId": 11, "tid": 70002},
	} {
		capture := defaultRenameCapture()
		capture.replies["EditPlaylist"] = []renameReply{{
			data: renameJSON(map[string]any{"retCode": 0, "result": result}),
		}}
		app := newRenameApp(t, true, capture)
		rec := callRenameRoute(t, app, `{"tid":70001,"name":"新名称"}`)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("result=%v status=%d body=%s", result, rec.Code, rec.Body.String())
		}
		if capture.countMethod("EditPlaylist") != 1 {
			t.Fatalf("EditPlaylist calls = %d", capture.countMethod("EditPlaylist"))
		}
	}
}

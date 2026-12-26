package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

// singerFollowCapture 桩传输：桌面平台不走 Android 匿名会话，一次业务调用对应一次 HTTP 请求。
type singerFollowCapture struct {
	calls   int
	body    []byte
	rawURL  string
	cookie  string
	referer string
	comm    map[string]any
	module  string
	method  string
	param   map[string]any
	subCode int
	dataRaw string // 子响应 data 原文；空则默认 {"code":0}
}

func (c *singerFollowCapture) RoundTrip(r *http.Request) (*http.Response, error) {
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
	dataRaw := c.dataRaw
	if dataRaw == "" {
		dataRaw = `{"code":0}`
	}
	respBody := `{"code":0,"req_0":{"code":` + strconv.Itoa(c.subCode) + `,"data":` + dataRaw + `}}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(respBody)),
	}, nil
}

func newSingerModuleForTest(t *testing.T, cred *qqmusic.Credential, rt http.RoundTripper) *SingerModule {
	t.Helper()
	cl, err := qqmusic.NewClient(cred, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: rt}))
	if err != nil {
		t.Fatal(err)
	}
	return NewSingerModule(cl)
}

func singerTestCred() *qqmusic.Credential {
	return &qqmusic.Credential{MusicID: 123, StrMusicID: "123", MusicKey: "KEY", LoginType: 2}
}

// TestSingerFollowParamPlatformAndSign 关注/取消关注共用同一 CGI，仅 opertype 不同；
// 桌面 comm（ct=19 / cv=2201）、Cookie 与 musics.fcg 上的 zzc 签名缺一不可。
func TestSingerFollowParamPlatformAndSign(t *testing.T) {
	const mid = "singerMid0000001"
	cases := []struct {
		name     string
		call     func(*SingerModule) (bool, error)
		operType float64
	}{
		{"follow", func(m *SingerModule) (bool, error) { return m.Follow(mid) }, 0},
		{"unfollow", func(m *SingerModule) (bool, error) { return m.Unfollow(mid) }, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := &singerFollowCapture{}
			m := newSingerModuleForTest(t, singerTestCred(), cap)
			ok, err := tc.call(m)
			if err != nil || !ok {
				t.Fatalf("ok=%v err=%v (want true, nil)", ok, err)
			}
			if cap.calls != 1 {
				t.Fatalf("upstream calls = %d, want 1", cap.calls)
			}
			if cap.module != "Concern.ConcernSystemServer" || cap.method != "cgi_concern_user_v2" {
				t.Fatalf("wrong cgi: %s.%s", cap.module, cap.method)
			}
			if cap.param["opertype"] != tc.operType || cap.param["source"] != float64(0) ||
				cap.param["encrypt_singerid"] != float64(1) {
				t.Fatalf("param = %v", cap.param)
			}
			userinfo, _ := cap.param["userinfo"].(map[string]any)
			if userinfo == nil || userinfo["userid"] != mid || userinfo["usertype"] != float64(1) {
				t.Fatalf("userinfo = %v, want userid=%s usertype=1", userinfo, mid)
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
		})
	}
}

// TestSingerFollowBusinessCode data.code=0 → (true, nil)；非 0（含负数）→ (false, ErrKindCGI 错误)。
func TestSingerFollowBusinessCode(t *testing.T) {
	cases := []struct {
		name string
		data string
		code int
		want bool
	}{
		{"zero", `{"code":0}`, 0, true},
		{"nonzero", `{"code":12345}`, 12345, false},
		{"negative", `{"code":-100}`, -100, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, call := range []func(*SingerModule) (bool, error){
				func(m *SingerModule) (bool, error) { return m.Follow("mid1") },
				func(m *SingerModule) (bool, error) { return m.Unfollow("mid1") },
			} {
				cap := &singerFollowCapture{dataRaw: tc.data}
				m := newSingerModuleForTest(t, singerTestCred(), cap)
				ok, err := call(m)
				if ok != tc.want {
					t.Fatalf("data=%s: ok=%v, want %v (err=%v)", tc.data, ok, tc.want, err)
				}
				if tc.want {
					if err != nil {
						t.Fatalf("data=%s: unexpected err=%v", tc.data, err)
					}
					continue
				}
				if err == nil {
					t.Fatalf("data=%s: expected error, got nil", tc.data)
				}
				e := qqmusic.AsAPIError(err)
				if e.Kind != qqmusic.ErrKindCGI || e.Code != tc.code || !strings.Contains(e.Message, strconv.Itoa(tc.code)) {
					t.Fatalf("data=%s: apiErr = %+v, want ErrKindCGI code=%d and Message containing code", tc.data, e, tc.code)
				}
			}
		})
	}
}

// TestSingerFollowMissingOrBadCode data 解析失败或缺有效 code → ErrKindData（NewDataError）。
func TestSingerFollowMissingOrBadCode(t *testing.T) {
	for _, dataRaw := range []string{`{}`, `{"code":"0"}`, `{"code":null}`, `null`, `"oops"`} {
		cap := &singerFollowCapture{dataRaw: dataRaw}
		m := newSingerModuleForTest(t, singerTestCred(), cap)
		ok, err := m.Follow("mid1")
		if err == nil || ok {
			t.Fatalf("data=%s: expected data error, got ok=%v err=%v", dataRaw, ok, err)
		}
		if e := qqmusic.AsAPIError(err); e.Kind != qqmusic.ErrKindData {
			t.Fatalf("data=%s: err kind = %v (%v), want ErrKindData", dataRaw, e.Kind, e)
		}
	}
}

// TestSingerFollowSubCodeErrors Propagate ParseCGIData 错误原样上抛（供 server 映射 401/429 与刷新重试）。
func TestSingerFollowSubCodeErrors(t *testing.T) {
	cases := []struct {
		subCode int
		kind    qqmusic.ErrorKind
	}{
		{1000, qqmusic.ErrKindCredentialExpired},
		{104400, qqmusic.ErrKindCredentialExpired},
		{104401, qqmusic.ErrKindCredentialExpired},
		{2000, qqmusic.ErrKindSignature},
		{2001, qqmusic.ErrKindRatelimited},
	}
	for _, tc := range cases {
		cap := &singerFollowCapture{subCode: tc.subCode}
		m := newSingerModuleForTest(t, singerTestCred(), cap)
		ok, err := m.Follow("mid1")
		if err == nil || ok {
			t.Fatalf("subCode=%d: expected error, got ok=%v err=%v", tc.subCode, ok, err)
		}
		if e := qqmusic.AsAPIError(err); e.Kind != tc.kind || e.Code != tc.subCode {
			t.Fatalf("subCode=%d: got kind=%v code=%d, want kind=%v code=%d", tc.subCode, e.Kind, e.Code, tc.kind, tc.subCode)
		}
	}
}

// TestSingerFollowEmptyMid 空 mid（含纯空白）在本地直接报错，上游零调用。
func TestSingerFollowEmptyMid(t *testing.T) {
	cap := &singerFollowCapture{}
	m := newSingerModuleForTest(t, singerTestCred(), cap)
	for _, mid := range []string{"", "   ", "\t\n"} {
		if ok, err := m.Follow(mid); err == nil || ok {
			t.Fatalf("Follow(%q): ok=%v err=%v, want error", mid, ok, err)
		}
		if ok, err := m.Unfollow(mid); err == nil || ok {
			t.Fatalf("Unfollow(%q): ok=%v err=%v, want error", mid, ok, err)
		}
	}
	if cap.calls != 0 {
		t.Fatalf("empty mid must not reach upstream, got %d calls", cap.calls)
	}
}

package qqmusic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 旧版 H5 评论点赞 fcgi。
//
// 新版 musicu.fcg 的点赞写方法在匿名探测下无法定位（CommentWriteServer 下
// PraiseComment 与不存在的方法同样返回 500005），而这条 H5 通路是 QQMusicApi /
// jsososo 等开源实现长期使用、且实测仍存活的点赞接口（匿名返回 code=1000
// "login check failed" = 路由与参数解析正常、只差登录态）。Cookie + g_tk 鉴权，
// 与 musicu web/desktop comm 同一套凭证口径。
const commentPraiseURL = "https://c.y.qq.com/base/fcgi-bin/fcg_global_comment_praise_h5.fcg"

// PraiseCommentH5 点赞（praise=true → cmd=1）或取消点赞（praise=false → cmd=2）一条评论。
// commentID 为上游评论 ID（CmId，形如 "1!xxxx"）。需要登录态。
//
// 旧 fcgi 与 musicu 的错误码体系不同：未登录 / cookie 过期返回 code=1000，
// 这里归一为 ErrKindCredentialInvalid，好让 server 层 call/call2 的
// 「登录守卫 + 过期刷新 + 重试一次」闭环接管（刷新后 cl.Credential() 已是新凭证）。
func (cl *Client) PraiseCommentH5(commentID string, praise bool) (json.RawMessage, error) {
	cred := cl.Credential()
	if !cred.HasLogin() {
		return nil, errCredentialInvalid("点赞需要登录, 未提供有效的登录凭证")
	}

	cmd := 2 // 取消点赞
	if praise {
		cmd = 1 // 点赞
	}

	// g_tk 与 web/desktop BuildComm 同一口径：hash33(MusicKey)；
	// uin 优先精确的 StrMusicID（长 wx uin 不走 float64）。
	params := url.Values{}
	params.Set("g_tk", strconv.FormatInt(GTK(cred), 10))
	params.Set("loginUin", credentialUinOrZero(cred))
	params.Set("hostUin", "0")
	params.Set("format", "json")
	params.Set("inCharset", "utf8")
	params.Set("outCharset", "GB2312")
	params.Set("cmd", strconv.Itoa(cmd))
	params.Set("reqtype", "2")
	params.Set("commentid", commentID)

	req, err := newRequest(http.MethodGet, commentPraiseURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}

	// H5 接口校验 Referer / 浏览器 UA；cookie 由当前 Credential 提供（uin + qm_keyst）。
	req.Header.Set("User-Agent", cl.UserAgent(PlatformWeb))
	req.Header.Set("Referer", "https://y.qq.com/")

	for k, v := range credentialCookies(cred) {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}

	_, body, err := cl.doRequest(req, 15*time.Second, false)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errData("点赞响应解析失败: " + err.Error())
	}

	if resp.Code == 0 {
		return json.RawMessage(`{"ok":true}`), nil
	}

	// 1000 = 登录校验失败（cookie 缺失 / 过期）→ 凭证失效，交给上层刷新重试。
	if resp.Code == 1000 {
		return nil, errCredentialInvalid("登录凭证已过期, 请重新登录")
	}

	msg := strings.TrimSpace(resp.Msg)
	if msg == "" {
		msg = fmt.Sprintf("点赞失败（上游 code=%d）", resp.Code)
	}

	return nil, errCGI(resp.Code, msg)
}

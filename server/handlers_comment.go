package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// 评论域 HTTP 层。
//
// 读接口（热评 / 最新 / 计数）匿名可用（上游对歌曲评论开放匿名读，实测未登录返回真实数据），
// 走 a.call(false)；写接口（发表 / 删除 / 点赞）必须登录，走 a.call(true) 或 bool 版 a.call2，
// 两者都带「登录守卫 + 凭证过期刷新 + 重试一次」闭环。点赞的上游通路是旧 H5 praise fcgi
// （见 qqmusic/comment_praise.go），其 1000 登录失效已归一为 ErrKindCredentialInvalid，
// 刷新后重试时 client 已换上新 cookie。

// commentPathSongID 从 /song/{song_id}/... 的路径段取数字歌曲 id，
// 路径缺失时回退 query 的 song_id（handleCommentHot / handleSongComments 共用）。
func commentPathSongID(r *http.Request) int64 {
	if v := r.PathValue("song_id"); v != "" {
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n != 0 {
			return n
		}
	}
	return queryInt64(r, "song_id", 0)
}

// commentBizQuery 读 biz_type / biz_sub_type，缺省 = 普通歌曲（1 / 2）。
func commentBizQuery(r *http.Request) (int, int) {
	return queryInt(r, "biz_type", 1), queryInt(r, "biz_sub_type", 2)
}

// handleCommentHot 热评分页（支持 LastCommentSeqNo 游标）。
// GET /song/{song_id}/comments/hot?page=&num=&last_seq=
// 旧的 GET /song/{song_id}/comments（无游标）仍由 handleSongComments 转调本函数。
func (a *App) handleCommentHot(w http.ResponseWriter, r *http.Request) {
	songID := commentPathSongID(r)
	if songID == 0 {
		writeErr(w, http.StatusBadRequest, -1, "缺少歌曲 id")
		return
	}
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 20)
	lastSeq := r.URL.Query().Get("last_seq")

	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.comment.GetHotComments(songID, page, num, lastSeq)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

// handleCommentNew 最新评论（分页 + 游标）。
// GET /song/{song_id}/comments/new?page=&num=&last_seq=
func (a *App) handleCommentNew(w http.ResponseWriter, r *http.Request) {
	songID := commentPathSongID(r)
	if songID == 0 {
		writeErr(w, http.StatusBadRequest, -1, "缺少歌曲 id")
		return
	}
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 20)
	lastSeq := r.URL.Query().Get("last_seq")
	bizType, bizSubType := commentBizQuery(r)

	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.comment.GetNewComments(songID, page, num, lastSeq, bizType, bizSubType)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

// handleCommentReplies 某条评论的回复列表（分页）。
// GET /comment/replies?root_cm_id=&page=&num=&last_seq=
//
// 列表接口的 SubComments 只是预览（常只有 1 条），这里补全整条回复串。
// page 从 1 开始；续页真正生效的是 last_seq 游标（见 GetReplyComments）。
// 参数名根评论 id 兼容两种叫法：quaver 客户端用 root_cm_id，quaver-astra 用 cm_id。
func (a *App) handleCommentReplies(w http.ResponseWriter, r *http.Request) {
	rootCmID := strings.TrimSpace(r.URL.Query().Get("root_cm_id"))
	if rootCmID == "" {
		rootCmID = strings.TrimSpace(r.URL.Query().Get("cm_id"))
	}
	if rootCmID == "" {
		writeErr(w, http.StatusBadRequest, -1, "缺少评论 id")
		return
	}
	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	num := queryInt(r, "num", 10)
	if num < 1 || num > 50 {
		num = 10
	}
	lastSeq := r.URL.Query().Get("last_seq")

	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.comment.GetReplyComments(rootCmID, page, num, lastSeq)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

// handleCommentCount 评论总数 / 展示文案。
// GET /song/{song_id}/comments/count
// 透传上游 data：{ response: { count, count_view, ... }, cmTabType }。
func (a *App) handleCommentCount(w http.ResponseWriter, r *http.Request) {
	songID := commentPathSongID(r)
	if songID == 0 {
		writeErr(w, http.StatusBadRequest, -1, "缺少歌曲 id")
		return
	}
	bizType, bizSubType := commentBizQuery(r)

	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.comment.GetCommentCount(songID, bizType, bizSubType)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

type commentAddBody struct {
	SongID     int64  `json:"song_id"`
	Content    string `json:"content"`
	ReplyCmID  string `json:"reply_cm_id"`
	BizType    int    `json:"biz_type"`
	BizSubType int    `json:"biz_sub_type"`
}

// handleCommentAdd 发表评论 / 回复。POST /song/{song_id}/comments
func (a *App) handleCommentAdd(w http.ResponseWriter, r *http.Request) {
	var body commentAddBody
	if !decodeBody(w, r, &body) {
		return
	}
	// 路径 id 优先于 body（REST 语义），body 兜底。
	if id := commentPathSongID(r); id != 0 {
		body.SongID = id
	}
	content := strings.TrimSpace(body.Content)
	if body.SongID == 0 {
		writeErr(w, http.StatusBadRequest, -1, "缺少歌曲 id")
		return
	}
	if content == "" {
		writeErr(w, http.StatusBadRequest, -1, "评论内容不能为空")
		return
	}
	if len([]rune(content)) > 500 {
		writeErr(w, http.StatusBadRequest, -1, "评论内容最长 500 字")
		return
	}

	raw, err := a.call(true, func() (json.RawMessage, error) {
		return a.comment.AddComment(body.SongID, content, strings.TrimSpace(body.ReplyCmID), body.BizType, body.BizSubType)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

type commentPraiseBody struct {
	CommentID string `json:"comment_id"`
	Praise    bool   `json:"praise"`
}

// handleCommentPraise 点赞 / 取消点赞。POST /comment/praise
// 走 bool 版 call2：登录守卫 + 过期刷新 + 重试一次（与歌单红心写接口同型）。
func (a *App) handleCommentPraise(w http.ResponseWriter, r *http.Request) {
	var body commentPraiseBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.CommentID = strings.TrimSpace(body.CommentID)
	if body.CommentID == "" {
		writeErr(w, http.StatusBadRequest, -1, "缺少评论 id")
		return
	}

	ok, err := a.call2(func() (bool, error) {
		return a.comment.PraiseComment(body.CommentID, body.Praise)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok, "praise": body.Praise})
}

type commentDeleteBody struct {
	CommentID string `json:"comment_id"`
}

// handleCommentDelete 删除自己的评论。POST /comment/delete
func (a *App) handleCommentDelete(w http.ResponseWriter, r *http.Request) {
	var body commentDeleteBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.CommentID = strings.TrimSpace(body.CommentID)
	if body.CommentID == "" {
		writeErr(w, http.StatusBadRequest, -1, "缺少评论 id")
		return
	}

	raw, err := a.call(true, func() (json.RawMessage, error) {
		return a.comment.DelComment(body.CommentID)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	// 上游「评论不存在」也返回成功；到这里 code=0 即删除已被接受。
	_ = raw
	writeOK(w, map[string]any{"ok": true})
}

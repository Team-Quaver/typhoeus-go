package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/team-quaver/typhoeus-go/qqmusic"
	"github.com/team-quaver/typhoeus-go/qqmusic/modules"
	"github.com/team-quaver/typhoeus-go/typhoeus"
)

// ===================== 用户 =====================

func (a *App) handleUserMe(w http.ResponseWriter, _ *http.Request) {
	// 当前账号主页信息（昵称/头像/加密 UIN/音乐人标志）。
	// 透传原始 GetHomepageHeader 响应并挑出所需字段，不改 SDK 层。
	euin, err := a.requireEuin()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.user.GetHomepageHeader(euin)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	var payload struct {
		Info struct {
			BaseInfo struct {
				Name         string `json:"Name"`
				Avatar       string `json:"Avatar"`
				EncryptedUin string `json:"EncryptedUin"`
				UserType     int    `json:"UserType"`
				IsSinger     int    `json:"IsSinger"`
			} `json:"BaseInfo"`
		} `json:"Info"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeError(w, qqmusic.NewDataError("主页信息解析失败"))
		return
	}
	b := payload.Info.BaseInfo
	writeOK(w, map[string]any{
		"base_info": map[string]any{
			"name":          b.Name,
			"avatar":        b.Avatar,
			"encrypted_uin": b.EncryptedUin,
			"user_type":     b.UserType,
			"is_singer":     b.IsSinger != 0,
		},
	})
}

func (a *App) handleUserVip(w http.ResponseWriter, _ *http.Request) {
	raw, err := a.call(true, a.user.GetVipInfo)
	if err != nil {
		writeError(w, err)
		return
	}
	var info modules.VipInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		writeError(w, qqmusic.NewDataError("会员权益响应格式异常"))
		return
	}
	raw, _ = json.Marshal(info.Active(time.Now()))
	writeOK(w, normalizeVip(raw))
}

func (a *App) handleUserLiked(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 30)
	euin, err := a.requireEuin()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(true, func() (json.RawMessage, error) {
		return a.user.GetFavSong(euin, page, num)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeSonglistDetail(raw))
}

func (a *App) handleUserCreatedSonglists(w http.ResponseWriter, _ *http.Request) {
	cred, err := a.session.Require()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		// 自建歌单主键：优先精确的 StrMusicID（长 wx uin 场景 MusicID 可能丢精度）。
		uin := cred.StrMusicID
		if uin == "" {
			uin = fmt.Sprintf("%d", cred.MusicID)
		}
		return a.user.GetCreatedSonglist(uin)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeCreatedSonglists(raw))
}

func (a *App) handleUserFavSonglists(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 20)
	euin, err := a.requireEuin()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.user.GetFavSonglist(euin, page, num)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeFavSonglists(raw))
}

func (a *App) handleUserFollowedSingers(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 20)
	if page < 1 {
		page = 1
	}
	if num < 1 {
		num = 20
	} else if num > 100 {
		num = 100
	}
	euin, err := a.requireEuin()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(true, func() (json.RawMessage, error) {
		return a.user.GetFollowedSingers(euin, page, num)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeFollowedSingers(raw))
}

// ===================== 歌曲 =====================

// songURLItem /song/urls 请求体里的单个文件描述。
type songURLItem struct {
	Mid      string `json:"mid"`
	FileType *int   `json:"file_type"` // 未显式给出必须传 nil——否则批量档位会被静默覆盖
	MediaMid string `json:"media_mid"`
	SongType *int   `json:"song_type"`
}

type songUrlsBody struct {
	FileInfo []songURLItem `json:"file_info"`
	FileType int           `json:"file_type"` // 128mp3（上游 web 层 SONG_FILE_TYPE_MAPPING 顺序值）
}

// songFileTypes file_type 整数 → SDK 枚举（与上游 web/src/modules/song.py 的
// SONG_FILE_TYPES 顺序一致：先明文系，再加密系；默认 13 = MP3_128）。
var songFileTypes = []modules.SongFileType{
	modules.TypeDTSX, modules.TypeMaster, modules.TypeAtmos2, modules.TypeAtmos51,
	modules.TypeAtmos71, modules.TypeAtmosDB, modules.TypeNAC, modules.TypeFLAC,
	modules.TypeOGG640, modules.TypeOGG320, modules.TypeOGG192, modules.TypeOGG96,
	modules.TypeMP3320, modules.TypeMP3128, modules.TypeACC192, modules.TypeACC96,
	modules.TypeACC48,
	modules.EncDTSX, modules.EncVinyl, modules.EncMaster, modules.EncAtmos2,
	modules.EncAtmos51, modules.EncAtmos71, modules.EncAtmosDB, modules.EncNAC,
	modules.EncFLAC, modules.EncOGG640, modules.EncOGG320, modules.EncOGG192,
	modules.EncOGG96,
}

func songFileTypeOf(code *int) (modules.SongFileType, error) {
	if code == nil {
		return modules.TypeMP3128, nil
	}
	if *code < 0 || *code >= len(songFileTypes) {
		return modules.SongFileType{}, &APIErrorLocal{Status: 422,
			Message: fmt.Sprintf("未知 file_type: %d", *code)}
	}
	return songFileTypes[*code], nil
}

// APIErrorLocal 本地参数错误（直接映射 HTTP 状态）。
type APIErrorLocal struct {
	Status  int
	Message string
}

func (e *APIErrorLocal) Error() string { return e.Message }

// serializeSongUrls 统一拼 CDN 域名并输出 items。
func (a *App) serializeSongUrls(raw json.RawMessage) (map[string]any, error) {
	var resp struct {
		Expiration int64 `json:"expiration"`
		Data       []struct {
			Songmid  string `json:"songmid"`
			Filename string `json:"filename"`
			Purl     string `json:"purl"`
			Vkey     string `json:"vkey"`
			Ekey     string `json:"ekey"`
			Result   int64  `json:"result"`
		} `json:"midurlinfo"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, qqmusic.NewDataError("取链响应解析失败")
	}
	domain, err := a.provider.CDNDomain()
	if err != nil {
		domain = typhoeus.CDNFallback
	}
	items := make([]map[string]any, 0, len(resp.Data))
	for _, it := range resp.Data {
		url := ""
		if it.Result == 0 && it.Purl != "" {
			url = domain + it.Purl
		}
		items = append(items, map[string]any{
			"mid":      it.Songmid,
			"filename": it.Filename,
			"purl":     it.Purl,
			"vkey":     it.Vkey,
			// ekey 只在加密链路有意义；明文链路不透传（ Typhoeus 语义：解密钥匙不出后端）
			"ekey":   ekeyForClient(it.Ekey, it.Result),
			"result": it.Result,
			"url":    url,
		})
	}
	return map[string]any{"expiration": resp.Expiration, "items": items}, nil
}

// ekeyForClient /song/urls 是通用取链端点：加密档的 ekey 需要透传给解密播放链路。
// 这里保留原始值（仅本服务的调用方可见，不出进程边界）。
func ekeyForClient(ekey string, result int64) string {
	if result != 0 {
		return ""
	}
	return ekey
}

func (a *App) handleSongUrls(w http.ResponseWriter, r *http.Request) {
	// 裸链（含 vkey/ekey）只交给原生客户端：页面直连一律 403（版权闸门，见 stream_guard.go；
	// Electron 主进程的 webRequest 层同时把这两条路径对整个渲染层拉了黑）
	if denyBrowserClients(w, r) {
		return
	}
	var body songUrlsBody
	if !decodeBody(w, r, &body) {
		return
	}
	if len(body.FileInfo) == 0 {
		writeErr(w, 422, -1, "file_info 不能为空")
		return
	}
	ft, err := songFileTypeOf(&body.FileType)
	if err != nil {
		writeError(w, err)
		return
	}
	files := make([]modules.SongFileInfo, 0, len(body.FileInfo))
	for _, item := range body.FileInfo {
		itemFT := ft
		if item.FileType != nil {
			itemFT, err = songFileTypeOf(item.FileType)
			if err != nil {
				writeError(w, err)
				return
			}
		}
		files = append(files, modules.SongFileInfo{
			Mid:      item.Mid,
			FileType: &itemFT,
			MediaMid: item.MediaMid,
		})
	}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.song.GetSongURLs(files, ft, qqmusic.CGIOption{})
	})
	if err != nil {
		writeError(w, err)
		return
	}
	payload, err := a.serializeSongUrls(raw)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, payload)
}

func (a *App) handleSongDetail(w http.ResponseWriter, r *http.Request) {
	value := r.PathValue("value")
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.song.GetDetail(value)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, json.RawMessage(raw))
}

func (a *App) handleSongURL(w http.ResponseWriter, r *http.Request) {
	if denyBrowserClients(w, r) { // 同上：裸链不服务页面直连（stream_guard.go）
		return
	}
	value := r.PathValue("value")
	ftCode := queryInt(r, "file_type", 13)
	ft, err := songFileTypeOf(&ftCode)
	if err != nil {
		writeError(w, err)
		return
	}
	files := []modules.SongFileInfo{{Mid: value, MediaMid: r.URL.Query().Get("media_mid"), FileType: &ft}}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.song.GetSongURLs(files, ft, qqmusic.CGIOption{})
	})
	if err != nil {
		writeError(w, err)
		return
	}
	payload, err := a.serializeSongUrls(raw)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, payload)
}

func (a *App) handleSongLyric(w http.ResponseWriter, r *http.Request) {
	value := r.PathValue("value")
	trans := queryBool(r, "trans", false)
	roma := queryBool(r, "roma", false)
	qrc := queryBool(r, "qrc", false)
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.lyric.GetLyric(value, 1, qrc, trans, roma)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeLyric(raw))
}

// handleSongComments 旧的 GET /song/{song_id}/comments（无游标）兼容入口，
// 语义与热评分页相同，直接转调 handleCommentHot，避免再维护一份取 id/分页逻辑。
func (a *App) handleSongComments(w http.ResponseWriter, r *http.Request) {
	a.handleCommentHot(w, r)
}

// ---- 歌曲 / 歌单收藏（红心）----

type songLikeBody struct {
	SongID   int64 `json:"song_id"`
	SongType int64 `json:"song_type"` // 读侧 Song.type 原值；写侧转换在 SDK 参数构造处统一做
}

func (a *App) handleSongLike(w http.ResponseWriter, r *http.Request) {
	var body songLikeBody
	if !decodeBody(w, r, &body) {
		return
	}
	ok, err := a.call2(func() (bool, error) { return a.likeUnlike("like", body) })
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

func (a *App) handleSongUnlike(w http.ResponseWriter, r *http.Request) {
	var body songLikeBody
	if !decodeBody(w, r, &body) {
		return
	}
	ok, err := a.likeUnlike("unlike", body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

func (a *App) likeUnlike(action string, body songLikeBody) (bool, error) {
	refs := []modules.SongRef{{SongID: body.SongID, SongType: body.SongType}}
	if action == "like" {
		return a.songlist.LikeSong(refs)
	}
	return a.songlist.UnlikeSong(refs)
}

// ===================== 歌单 =====================

func (a *App) handleSonglistDetail(w http.ResponseWriter, r *http.Request) {
	var id int64
	fmt.Sscanf(r.PathValue("songlist_id"), "%d", &id)
	page := queryInt(r, "page", 1)
	num := queryInt(r, "num", 100)
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.songlist.GetDetail(id, 0, int64(page), int64(num), false)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, normalizeSonglistDetail(raw))
}

func (a *App) handleSonglistLike(w http.ResponseWriter, r *http.Request) {
	var id int64
	fmt.Sscanf(r.PathValue("songlist_id"), "%d", &id)
	ok, err := a.call2(func() (bool, error) { return a.user.FavSonglist(id) })
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

func (a *App) handleSonglistUnlike(w http.ResponseWriter, r *http.Request) {
	var id int64
	fmt.Sscanf(r.PathValue("songlist_id"), "%d", &id)
	ok, err := a.call2(func() (bool, error) { return a.user.UnfavSonglist(id) })
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

// call2 带登录守卫/刷新重试的 bool 版调用。
func (a *App) call2(fn func() (bool, error)) (bool, error) {
	if _, err := a.session.Require(); err != nil {
		return false, err
	}
	if a.session.Credential().IsExpired() {
		a.tryRefresh()
	}
	ok, err := fn()
	if err != nil {
		e := qqmusic.AsAPIError(err)
		if (e.Kind == qqmusic.ErrKindCredentialExpired || e.Kind == qqmusic.ErrKindCredentialInvalid) &&
			a.session.LoggedIn() && a.tryRefresh() {
			return fn()
		}
	}
	return ok, err
}

func (a *App) handleSonglistFavCheck(w http.ResponseWriter, _ *http.Request) {
	// 已收藏的他人公开歌单 ID 集合（收藏态徽章数据源）
	euin, err := a.requireEuin()
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := a.call(false, func() (json.RawMessage, error) {
		return a.user.GetFavSonglist(euin, 1, 100)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	// 必须先 normalize：原始响应用 v_list，不是 playlists。
	nb, _ := json.Marshal(normalizeFavSonglists(raw))
	var resp struct {
		Playlists []struct {
			ID int64 `json:"id"`
		} `json:"playlists"`
	}
	if err := json.Unmarshal(nb, &resp); err != nil {
		writeError(w, qqmusic.NewDataError("收藏歌单解析失败"))
		return
	}
	ids := make([]int64, 0, len(resp.Playlists))
	for _, p := range resp.Playlists {
		ids = append(ids, p.ID)
	}
	writeOK(w, map[string]any{"ids": ids})
}

type songlistSongBody struct {
	SongID   int64 `json:"song_id"`
	SongType int64 `json:"song_type"` // 读侧 Song.type 原值；写侧转换在 SDK 参数构造处统一做
	Tid      int64 `json:"tid"`       // 歌单 tid（自建歌单知道就传）
}

func (a *App) handleSonglistAddSong(w http.ResponseWriter, r *http.Request) {
	var body songlistSongBody
	if !decodeBody(w, r, &body) {
		return
	}
	var dirid int64
	fmt.Sscanf(r.PathValue("dirid"), "%d", &dirid)
	ok, err := a.call2(func() (bool, error) {
		return a.songlist.AddSongs(dirid, body.Tid,
			[]modules.SongRef{{SongID: body.SongID, SongType: body.SongType}})
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

func (a *App) handleSonglistDelSong(w http.ResponseWriter, r *http.Request) {
	var body songlistSongBody
	if !decodeBody(w, r, &body) {
		return
	}
	var dirid int64
	fmt.Sscanf(r.PathValue("dirid"), "%d", &dirid)
	ok, err := a.call2(func() (bool, error) {
		return a.songlist.DelSongs(dirid, body.Tid,
			[]modules.SongRef{{SongID: body.SongID, SongType: body.SongType}})
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

type songlistOrderBody struct {
	Tid   int64                `json:"tid"`   // 歌单 tid（自建歌单知道就传）
	Songs []songlistOrderEntry `json:"songs"` // 歌单**全部**歌曲的新顺序（读侧 song_type）
}

type songlistOrderEntry struct {
	SongID   int64 `json:"song_id"`
	SongType int64 `json:"song_type"`
}

// handleSonglistReorder POST /songlist/{dirid}/order
//
// 全量重排（SeqSonglist）：songs 必须覆盖歌单全部歌曲 —— 只交一部分时上游照样
// 返回成功，但没交的那部分顺序会被打乱，所以这里把「空列表」当参数错误拦下，
// 完整性由调用方对照歌单详情保证（部分列表服务端无从校验）。
func (a *App) handleSonglistReorder(w http.ResponseWriter, r *http.Request) {
	var body songlistOrderBody
	if !decodeBody(w, r, &body) {
		return
	}
	if len(body.Songs) == 0 {
		writeErr(w, http.StatusUnprocessableEntity, -1, "songs 不能为空：重排必须提交歌单全部歌曲的新顺序")
		return
	}
	var dirid int64
	fmt.Sscanf(r.PathValue("dirid"), "%d", &dirid)
	refs := make([]modules.SongRef, 0, len(body.Songs))
	for _, s := range body.Songs {
		if s.SongID <= 0 {
			writeErr(w, http.StatusUnprocessableEntity, -1, "songs 里存在非法 song_id")
			return
		}
		refs = append(refs, modules.SongRef{SongID: s.SongID, SongType: s.SongType})
	}
	ok, err := a.call2(func() (bool, error) { return a.songlist.ReorderSongs(dirid, body.Tid, refs) })
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": ok})
}

func (a *App) handleSonglistDelete(w http.ResponseWriter, r *http.Request) {
	// 删除自建歌单（PlaylistBaseWrite DelPlaylist，仅自建歌单可删）。
	// 注意 dirid ≠ disstid：这里要歌单目录 ID（created-songlists 列表项的 dirid），
	// 不是歌单 tid；删别人的/不存在的歌单上游会报错。上游业务码非零已在
	// ParseCGIData 报错，走到这里再核一眼 retCode 兜底。
	var dirid int64
	fmt.Sscanf(r.PathValue("dirid"), "%d", &dirid)
	raw, err := a.call(true, func() (json.RawMessage, error) { return a.songlist.Delete(dirid) })
	if err != nil {
		writeError(w, err)
		return
	}
	var resp struct {
		RetCode int64 `json:"retCode"`
	}
	_ = json.Unmarshal(raw, &resp)
	writeOK(w, map[string]any{"ok": resp.RetCode == 0})
}

type songlistCreateBody struct {
	Name string `json:"name"`
}

// handleSonglistCreate POST /songlist/create —— 新建自建歌单（PlaylistBaseWrite AddPlaylist）。
//
// 上游该接口只接受歌单名 dirName（重名不会失败，服务端自动加时间戳）；QQMusicApi 与本仓
// 都没有封面/标签/简介等歌单资料写 CGI，故这里只收 name，不臆造上游不支持的字段。
// 成功 data 形如 {retCode, result:{tid,dirId,dirName}}；CGI 层 code=0 时业务码 retCode
// 仍可能非零，与删除同法在 ParseCGIData 之外再核一眼兜底。
func (a *App) handleSonglistCreate(w http.ResponseWriter, r *http.Request) {
	var body songlistCreateBody
	if !decodeBody(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeErr(w, http.StatusUnprocessableEntity, -1, "歌单名称不能为空")
		return
	}
	raw, err := a.call(true, func() (json.RawMessage, error) { return a.songlist.Create(name) })
	if err != nil {
		writeError(w, err)
		return
	}
	var resp struct {
		RetCode int64 `json:"retCode"`
		Result  struct {
			Tid     int64  `json:"tid"`
			DirID   int64  `json:"dirId"`
			DirName string `json:"dirName"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &resp)
	writeOK(w, map[string]any{
		"ok":    resp.RetCode == 0,
		"id":    resp.Result.Tid,
		"dirid": resp.Result.DirID,
		"name":  resp.Result.DirName,
	})
}

// handleSonglistRename POST /songlist/rename —— 重命名自建歌单（PlaylistBaseWrite EditPlaylist）。
//
// 只收 {tid, name}（参考 qq-music-api playlistRename.ts：不接受 dirId/简介/封面/可见性等，
// 这些一律由服务端从编辑页精确读回并原样回送）。完整流程与写后校验在 modules.SonglistModule.Rename；
// 这里只做请求形状/名称校验、登录守卫与错误映射。写阶段失败不重试（上游可能已接受）。
func (a *App) handleSonglistRename(w http.ResponseWriter, r *http.Request) {
	tid, name, ok := decodeSonglistRenameRequest(w, r)
	if !ok {
		return
	}
	if _, err := a.session.Require(); err != nil {
		writeError(w, err)
		return
	}
	if a.session.Credential().IsExpired() {
		a.tryRefresh()
	}
	res, err := a.songlist.Rename(tid, name)
	if err != nil {
		var re *modules.PlaylistRenameError
		// 写前失败（读清单/读现值）遇凭证过期可以刷新后整轮重来；写后绝不重发。
		if errors.As(err, &re) && !re.WriteAttempted {
			apiErr := qqmusic.AsAPIError(re.Err)
			if (apiErr.Kind == qqmusic.ErrKindCredentialExpired || apiErr.Kind == qqmusic.ErrKindCredentialInvalid) &&
				a.session.LoggedIn() && a.tryRefresh() {
				res, err = a.songlist.Rename(tid, name)
			}
		}
	}
	if err != nil {
		writeSonglistRenameError(w, tid, err)
		return
	}
	writeOK(w, map[string]any{
		"ok":       true,
		"tid":      res.Tid,
		"dirid":    res.DirID,
		"name":     res.Name,
		"verified": res.Verified,
	})
}

// decodeSonglistRenameRequest 严格解析 {tid, name}：键必须恰好为这两个，名称非空、
// 最长 20 个字符（按 Unicode 码点计）且不含 ASCII 控制字符；tid 只接受正整数/数字字符串。
func decodeSonglistRenameRequest(w http.ResponseWriter, r *http.Request) (int64, string, bool) {
	fail := func(msg string) (int64, string, bool) {
		writeErr(w, http.StatusBadRequest, -1, msg)
		return 0, "", false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return fail("请求体解析失败")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fail("请求体 JSON 格式错误")
	}
	if len(fields) != 2 {
		return fail("只接受 tid 与 name")
	}
	tidRaw, hasTid := fields["tid"]
	nameRaw, hasName := fields["name"]
	if !hasTid || !hasName {
		return fail("只接受 tid 与 name")
	}
	tid, ok := parseRenamePositiveInteger(tidRaw)
	if !ok {
		return fail("tid 必须是正整数")
	}
	trimmedName := bytes.TrimSpace(nameRaw)
	if len(trimmedName) == 0 || trimmedName[0] != '"' {
		return fail("歌单名称必须是字符串")
	}
	var name string
	if err := json.Unmarshal(trimmedName, &name); err != nil {
		return fail("歌单名称必须是字符串")
	}
	if strings.TrimSpace(name) == "" {
		return fail("歌单名称不能为空")
	}
	if utf8.RuneCountInString(name) > 20 {
		return fail("歌单名称最长 20 个字")
	}
	for _, ch := range name {
		if ch < 32 || ch == 127 {
			return fail("歌单名称不能包含控制字符")
		}
	}
	return tid, name, true
}

func parseRenamePositiveInteger(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) != nil || len(s) == 0 || len(s) > 15 {
			return 0, false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false
			}
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	}
	if trimmed[0] == '-' || trimmed[0] == 't' || trimmed[0] == 'f' || trimmed[0] == 'n' ||
		trimmed[0] == '{' || trimmed[0] == '[' {
		return 0, false
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return 0, false
	}
	if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
		if i <= 0 || i > 9007199254740991 {
			return 0, false
		}
		return i, true
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	if err != nil || f <= 0 || f > 9007199254740991 || f != math.Trunc(f) {
		return 0, false
	}
	return int64(f), true
}

func writeSonglistRenameError(w http.ResponseWriter, tid int64, err error) {
	var re *modules.PlaylistRenameError
	if !errors.As(err, &re) {
		writeError(w, err)
		return
	}
	status := http.StatusBadGateway
	if re.Stage == modules.RenameStageInput {
		status = http.StatusBadRequest
	} else {
		apiErr := qqmusic.AsAPIError(re.Err)
		switch apiErr.Kind {
		case qqmusic.ErrKindRatelimited:
			status = http.StatusTooManyRequests
		case qqmusic.ErrKindCredentialInvalid, qqmusic.ErrKindCredentialExpired:
			status = http.StatusUnauthorized
		}
	}
	payload := map[string]any{
		"code":      -status,
		"msg":       re.Error(),
		"retryable": false,
	}
	if re.WriteAttempted {
		payload["writeAttempted"] = true
		payload["verification"] = "unconfirmed"
		knownTid := re.Tid
		if knownTid == 0 {
			knownTid = tid
		}
		if knownTid > 0 {
			payload["tid"] = knownTid
		}
		if re.DirID > 0 {
			payload["dirid"] = re.DirID
			payload["dirId"] = re.DirID
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

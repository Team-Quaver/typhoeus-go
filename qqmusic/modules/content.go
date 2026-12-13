package modules

import (
	"encoding/json"
	"strconv"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

// LyricModule 歌词域接口。
type LyricModule struct{ cl *qqmusic.Client }

// NewLyricModule 构造。
func NewLyricModule(cl *qqmusic.Client) *LyricModule { return &LyricModule{cl: cl} }

// GetLyric 歌词原始数据（crypt=1 的密文 / 明文按上游返回）。
// qrc=逐字歌词；trans=翻译；roma=罗马音。needSingingAnnotations 保持布尔原样。
func (m *LyricModule) GetLyric(value string, songType int, qrc, trans, roma bool) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("crypt", 1).
		Set("lrc_t", 0).
		Set("qrc", bool2i(qrc)).
		Set("qrc_t", 0).
		Set("roma", bool2i(roma)).
		Set("roma_t", 0).
		Set("trans", bool2i(trans)).
		Set("trans_t", 0).
		Set("needSingingAnnotations", false).
		Set("type", songType)
	if isDigits(value) {
		param.Set("songId", json.Number(value))
	} else {
		param.Set("songMid", value)
	}
	data, err := m.cl.CgiCall("music.musichallSong.PlayLyricInfo", "GetPlayLyricInfo", param,
		qqmusic.CGIOption{PreserveBool: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

func bool2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SearchModule 搜索域接口。
type SearchModule struct{ cl *qqmusic.Client }

// NewSearchModule 构造。
func NewSearchModule(cl *qqmusic.Client) *SearchModule { return &SearchModule{cl: cl} }

// GetHotkey 热搜词。
func (m *SearchModule) GetHotkey() (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("search_id", randomSearchID())
	data, err := m.cl.CgiCall("music.musicsearch.HotkeyService", "GetHotkeyForQQMusicMobile", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// Complete 搜索词补全建议。
func (m *SearchModule) Complete(keyword string) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("search_id", randomSearchID()).
		Set("query", keyword).
		Set("num_per_page", 0).
		Set("page_idx", 0)
	data, err := m.cl.CgiCall("music.smartboxCgi.SmartBoxCgi", "GetSmartBoxResult", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// ByType 类型搜索（固定 Android 平台）。
// search_type: 0歌曲 1歌手 2专辑 3歌单 4MV 7歌词 8用户 10彩铃 15节目专辑 18节目。
func (m *SearchModule) ByType(keyword string, searchType, page, num int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("searchid", randomSearchID()).
		Set("query", keyword).
		Set("search_type", searchType).
		Set("num_per_page", num).
		Set("page_num", page).
		Set("highlight", 1).
		Set("grp", true).
		Set("selectors", qqmusic.NewJObj()).
		Set("vec_selectors", &qqmusic.JArr{})
	data, err := m.cl.CgiCall("music.search.SearchCgiService", "DoSearchForQQMusicMobile", param,
		qqmusic.CGIOption{Platform: qqmusic.PlatformAndroid})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// General 综合搜索。
func (m *SearchModule) General(keyword string, page, num int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("searchid", randomSearchID()).
		Set("search_type", 100).
		Set("page_num", num).
		Set("query", keyword).
		Set("page_id", page).
		Set("highlight", true).
		Set("grp", true)
	data, err := m.cl.CgiCall("music.adaptor.SearchAdaptor", "do_search_v2", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// AlbumModule 专辑域接口。
type AlbumModule struct{ cl *qqmusic.Client }

// NewAlbumModule 构造。
func NewAlbumModule(cl *qqmusic.Client) *AlbumModule { return &AlbumModule{cl: cl} }

// GetDetail 专辑详情（数字 ID 或 MID）。
func (m *AlbumModule) GetDetail(value string) (json.RawMessage, error) {
	param := qqmusic.NewJObj()
	if isDigits(value) {
		param.Set("albumId", json.Number(value))
	} else {
		param.Set("albumMId", value)
	}
	data, err := m.cl.CgiCall("music.musichallAlbum.AlbumInfoServer", "GetAlbumDetail", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetSongs 专辑歌曲列表（分页）。
func (m *AlbumModule) GetSongs(value string, page, num int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("begin", num*(page-1)).
		Set("num", num)
	if isDigits(value) {
		param.Set("albumId", json.Number(value))
	} else {
		param.Set("albumMid", value)
	}
	data, err := m.cl.CgiCall("music.musichallAlbum.AlbumSongList", "GetAlbumSongList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// CommentModule 评论域接口。
type CommentModule struct{ cl *qqmusic.Client }

// NewCommentModule 构造。
func NewCommentModule(cl *qqmusic.Client) *CommentModule { return &CommentModule{cl: cl} }

// GetHotComments 歌曲热评（分页）。lastSeqNo 为上一页最后一条 SeqNo（首页传空），
// 用可变参数保持旧的三参调用（handleSongComments）不变。
func (m *CommentModule) GetHotComments(bizID int64, page, num int, lastSeqNo ...string) (json.RawMessage, error) {
	seq := ""
	if len(lastSeqNo) > 0 {
		seq = lastSeqNo[0]
	}
	param := qqmusic.NewJObj().
		Set("BizType", 1).
		Set("BizId", intToString(bizID)).
		Set("LastCommentSeqNo", seq).
		Set("PageSize", num).
		Set("PageNum", page-1).
		Set("HotType", 1).
		Set("WithAirborne", 0).
		Set("PicEnable", 1).
		Set("BizSubType", 2)
	data, err := m.cl.CgiCall("music.globalComment.CommentRead", "GetHotCommentList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// commentBiz 归一评论业务类型：默认歌曲（BizType=1）+ 普通歌曲子类型（BizSubType=2）。
func commentBiz(bizType, bizSubType int) (int, int) {
	if bizType == 0 {
		bizType = 1
	}
	if bizSubType == 0 && bizType == 1 {
		bizSubType = 2
	}
	return bizType, bizSubType
}

// GetCommentCount 评论总数。返回 data.response.{count,count_view,...}；
// count_view 是面向展示的缩写（如 "10w+"），角标 99+ 口径仍用 count 数字。
func (m *CommentModule) GetCommentCount(bizID int64, bizType, bizSubType int) (json.RawMessage, error) {
	bizType, bizSubType = commentBiz(bizType, bizSubType)
	req := qqmusic.NewJObj().
		Set("biz_id", intToString(bizID)).
		Set("biz_type", bizType)
	if bizSubType != 0 {
		req.Set("biz_sub_type", bizSubType)
	}
	param := qqmusic.NewJObj().Set("request", req)

	data, err := m.cl.CgiCall("music.globalComment.CommentCountSrv", "GetCmCount", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetNewComments 最新评论（分页）。lastSeqNo 为上一页最后一条的 SeqNo，首页传空串。
// 返回 data.CommentList.{Comments,HasMore,Total,NextOffset} 与 data.TotalCmNum。
func (m *CommentModule) GetNewComments(bizID int64, page, num int, lastSeqNo string, bizType, bizSubType int) (json.RawMessage, error) {
	bizType, bizSubType = commentBiz(bizType, bizSubType)
	param := qqmusic.NewJObj().
		Set("PageSize", num).
		Set("PageNum", page-1).
		Set("HashTagID", "").
		Set("BizType", bizType).
		Set("PicEnable", 1).
		Set("LastCommentSeqNo", lastSeqNo).
		Set("SelfSeeEnable", 1).
		Set("BizId", intToString(bizID)).
		Set("AudioEnable", 1)
	if bizSubType != 0 {
		param.Set("BizSubType", bizSubType)
	}

	data, err := m.cl.CgiCall("music.globalComment.CommentRead", "GetNewCommentList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetReplyComments 某条根评论下的回复列表（GetReplyCommentList，分页）。
//
// 外层评论列表里的 SubComments 只是**预览**（通常 1 条，且没有 SeqNo / PubTime），
// 完整的子评论必须走这个接口。page 从 1 开始；续页真正生效的是游标而不是 PageNum：
// 传上一页最后一条 SeqNo 到 LastCommentSeqNo，同时把 LastRankScore 从 "" 换成 "0"
// （只传 SeqNo、RankScore 仍为空时上游会把第一页原样再给一遍）。HasMore 上游并不
// 总准，由调用方按首页 Total + 已取条数（或空页）判断。
func (m *CommentModule) GetReplyComments(rootCmID string, page, num int, lastSeqNo string) (json.RawMessage, error) {
	rankScore := ""
	if lastSeqNo != "" {
		rankScore = "0"
	}
	param := qqmusic.NewJObj().
		Set("RootCmId", rootCmID).
		Set("LastCommentSeqNo", lastSeqNo).
		Set("PageSize", num).
		Set("LastRankScore", rankScore).
		Set("RankType", 1).
		Set("PicEnable", 1).
		Set("PageNum", page-1)

	data, err := m.cl.CgiCall("music.globalComment.CommentRead", "GetReplyCommentList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// AddComment 发表评论；replyCmID 非空时为回复指定评论（RepliedCmId）。需要登录。
// 返回 data.{SubCode,Msg,AddedCmId,ParentCmId,Floor,VerifyUrl}。
func (m *CommentModule) AddComment(bizID int64, content, replyCmID string, bizType, bizSubType int) (json.RawMessage, error) {
	bizType, bizSubType = commentBiz(bizType, bizSubType)
	param := qqmusic.NewJObj().
		Set("Content", content).
		Set("BizType", bizType).
		Set("BizId", intToString(bizID))
	if replyCmID != "" {
		param.Set("RepliedCmId", replyCmID)
	}
	if bizSubType != 0 {
		param.Set("BizSubType", bizSubType)
	}

	data, err := m.cl.CgiCall("music.globalComment.CommentWriteServer", "AddComment", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// DelComment 删除自己的评论（评论不存在也视为成功）。需要登录。
func (m *CommentModule) DelComment(cmID string) (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("CommentId", cmID)
	data, err := m.cl.CgiCall("music.globalComment.CommentWriteServer", "DelComment", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// PraiseComment 点赞 / 取消点赞（旧 H5 praise fcgi，见 qqmusic.Client.PraiseCommentH5）。需要登录。
func (m *CommentModule) PraiseComment(cmID string, praise bool) (bool, error) {
	if _, err := m.cl.PraiseCommentH5(cmID, praise); err != nil {
		return false, err
	}
	return true, nil
}

func intToString(v int64) string { return strconv.FormatInt(v, 10) }

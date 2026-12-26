package modules

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

// SingerModule 歌手域接口。
type SingerModule struct{ cl *qqmusic.Client }

// NewSingerModule 构造。
func NewSingerModule(cl *qqmusic.Client) *SingerModule { return &SingerModule{cl: cl} }

// GetInfo 歌手主页基本信息（固定 Android 平台）。
func (m *SingerModule) GetInfo(mid string) (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("SingerMid", mid)
	data, err := m.cl.CgiCall("music.UnifiedHomepage.UnifiedHomepageSrv", "GetHomepageHeader", param,
		qqmusic.CGIOption{Platform: qqmusic.PlatformAndroid})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetSongsList 歌手歌曲列表。
// order：1=按热度（热门）、2=按发行时间倒序（最新发布）——必须显式透传，
// 否则「新歌」标签拿到的与热门相同、去重后恒为空。
func (m *SingerModule) GetSongsList(mid string, page, num, order int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("singerMid", mid).
		Set("order", order).
		Set("number", num).
		Set("begin", num*(page-1))
	data, err := m.cl.CgiCall("musichall.song_list_server", "GetSingerSongList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetAlbumList 歌手专辑列表。
func (m *SingerModule) GetAlbumList(mid string, page, num, order int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("singerMid", mid).
		Set("order", order).
		Set("number", num).
		Set("begin", num*(page-1))
	data, err := m.cl.CgiCall("music.musichallAlbum.AlbumListServer", "GetAlbumList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// GetSimilar 相似歌手。
func (m *SingerModule) GetSimilar(mid string, number int) (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("singerMid", mid).Set("number", number)
	data, err := m.cl.CgiCall("music.SimilarSingerSvr", "GetSimilarSingerList", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// Follow 关注歌手。桌面端 cgi_concern_user_v2 需登录并携带 zzc 签名；
// 同时带官方桌面端播放器页 Referer，与网页/桌面客户端请求来源保持一致。
// 子响应 code 与 data.code 均为 0 才返回 true；data.code 非 0 以 ErrKindCGI 报错。
func (m *SingerModule) Follow(mid string) (bool, error) {
	return m.setFollow(mid, 0)
}

// Unfollow 取消关注歌手。返回值口径同 Follow。
func (m *SingerModule) Unfollow(mid string) (bool, error) {
	return m.setFollow(mid, 1)
}

func (m *SingerModule) setFollow(mid string, operType int) (bool, error) {
	if strings.TrimSpace(mid) == "" {
		return false, qqmusic.NewDataError("缺少歌手 mid")
	}
	param := qqmusic.NewJObj().
		Set("opertype", operType).
		Set("source", 0).
		Set("encrypt_singerid", 1).
		Set("userinfo", qqmusic.NewJObj().Set("usertype", 1).Set("userid", mid))
	item, err := m.cl.CgiCall("Concern.ConcernSystemServer", "cgi_concern_user_v2", param,
		qqmusic.CGIOption{RequireLogin: true, Platform: qqmusic.PlatformDesktop, Sign: true,
			Headers: map[string]string{"Referer": "https://y.qq.com/portal/player.html"}})
	if err != nil {
		return false, err
	}
	data, err := qqmusic.ParseCGIData(item, nil)
	if err != nil {
		return false, err
	}
	var raw struct {
		Code *int64 `json:"code"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || raw.Code == nil {
		return false, qqmusic.NewDataError("关注歌手响应缺少有效的 code")
	}
	if *raw.Code != 0 {
		logWarn("关注歌手接口返回非零业务码 operType=%d code=%d", operType, *raw.Code)
		msgFormat := "关注歌手失败：上游返回业务错误码 %d"
		if operType != 0 {
			msgFormat = "取消关注歌手失败：上游返回业务错误码 %d"
		}
		return false, &qqmusic.APIError{
			Kind:    qqmusic.ErrKindCGI,
			Code:    int(*raw.Code),
			Message: fmt.Sprintf(msgFormat, *raw.Code),
			Data:    string(data),
		}
	}
	return true, nil
}

// GetDesc 歌手描述原始响应（wiki 百科 XML + ex_info 扩展）。
func (m *SingerModule) GetDesc(mids []string) (json.RawMessage, error) {
	arr := &qqmusic.JArr{}
	for _, mid := range mids {
		*arr = append(*arr, mid)
	}
	param := qqmusic.NewJObj().
		Set("singer_mids", arr).
		Set("group_singer", true).
		Set("wiki_singer", true).
		Set("ex_singer", true).
		Set("pic", true).
		Set("photos", true)
	data, err := m.cl.CgiCall("music.musichallSinger.SingerInfoInter", "GetSingerDetail", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// ExtractWikiDesc 从歌手详情原始 JSON 里取出归一化的描述字段。
// 百科简介（wiki <desc>）优先，回退 ex_info.desc；area 枚举转展示文案。

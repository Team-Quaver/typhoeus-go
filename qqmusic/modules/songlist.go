package modules

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

// SonglistModule 歌单域接口。
type SonglistModule struct{ cl *qqmusic.Client }

// NewSonglistModule 构造。
func NewSonglistModule(cl *qqmusic.Client) *SonglistModule { return &SonglistModule{cl: cl} }

// SongRef 写操作用的歌曲引用 (songId, songType)。
// SongType 一律填**读侧** Song.type 原值（get_detail 等读取接口的返回值）；
// 写侧转换由 ToSonglistWriteType 在参数构造处统一完成，调用方不做偏移。
type SongRef struct {
	SongID   int64
	SongType int64
}

// ToSonglistWriteType 把读侧 Song.type 映射成歌单写接口的 songType。
// 依据 QQ 音乐 Android 20.9.0.8 parser.d.d / newfolderprotocol.d.c 的两阶段映射
// （上游 QQMusicApi PR 306）：0/1 → 0；5/111/112/113 保持原值；其余 → 1。
// 旧口径「读侧 - 1」只是普通歌（1→0）碰巧对：特殊类型按偏移发出去，
// 上游 retCode=0 但歌单毫无变化（静默空操作）。
func ToSonglistWriteType(songType int64) int64 {
	switch songType {
	case 0, 1:
		return 0
	case 5, 111, 112, 113:
		return songType
	default:
		return 1
	}
}

// songlistOperParam 歌单写操作最小参数。
func songlistOperParam(dirid, tid int64, songs []SongRef) *qqmusic.JObj {
	items := &qqmusic.JArr{}
	for _, s := range songs {
		*items = append(*items, qqmusic.NewJObj().
			Set("songId", s.SongID).
			Set("songType", ToSonglistWriteType(s.SongType)))
	}
	return qqmusic.NewJObj().
		Set("dirId", dirid).
		Set("tid", tid).
		Set("bFmtUtf8", true).
		Set("v_songInfo", items)
}

// GetDetail 歌单详情（含歌曲列表；每日三十首也走这里，disstid=dirid=202）。
func (m *SonglistModule) GetDetail(songlistID, dirid, page, num int64, onlysong bool) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("disstid", songlistID).
		Set("dirid", dirid).
		Set("tag", true).
		Set("song_begin", num*(page-1)).
		Set("song_num", num).
		Set("userinfo", true).
		Set("orderlist", true).
		Set("onlysonglist", onlysong)
	data, err := m.cl.CgiCall("music.srfDissInfo.DissInfo", "CgiGetDiss", param, qqmusic.CGIOption{})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// AddSongs 加歌到自建歌单。已存在也返回 true；上游 80092 压成 false（确凿失败，
// 与上游 SDK 同口径 —— 调用方必须把 false 当失败，别显示「已加入」）。
//
// 注意：AddSonglist 上游带 preserve_bool（bFmtUtf8 以 JSON true 发送）；
// DelSonglist 不带（true → 1），与 vendor 实现逐项对齐。
func (m *SonglistModule) AddSongs(dirid, tid int64, songs []SongRef) (bool, error) {
	return m.writeSongs("AddSonglist", dirid, tid, songs, true)
}

// DelSongs 从歌单移除歌曲。不存在也返回 true。
func (m *SonglistModule) DelSongs(dirid, tid int64, songs []SongRef) (bool, error) {
	return m.writeSongs("DelSonglist", dirid, tid, songs, false)
}

func (m *SonglistModule) writeSongs(method string, dirid, tid int64, songs []SongRef, preserveBool bool) (bool, error) {
	item, err := m.cl.CgiCall("music.musicasset.PlaylistDetailWrite", method,
		songlistOperParam(dirid, tid, songs),
		qqmusic.CGIOption{RequireLogin: true, PreserveBool: preserveBool})
	if err != nil {
		return false, err
	}
	// 子响应业务码必须校验：80092 之类走 code 而不是 data.retCode，
	// 不解析就会把「无变化/被拒」当成 retCode=0 的假成功。
	data, err := qqmusic.ParseCGIData(item, nil)
	if err != nil {
		if e := qqmusic.AsAPIError(err); e.Kind == qqmusic.ErrKindCGI && e.Code == 80092 {
			return false, nil
		}
		return false, err
	}
	return songlistWriteResult(data)
}

// ReorderSongs 按给定顺序重排歌单歌曲（SeqSonglist，上游 QQMusicApi PR 307）。
//
// songs 必须是歌单内**全部**歌曲的新顺序：只提交部分歌曲时上游同样返回成功，
// 但未提交歌曲的顺序会被打乱；包含歌单中不存在的歌曲时上游报 80095。
// SongType 用读侧 Song.type 原值；dirid 是歌单目录 ID（「我喜欢」= 201）。
func (m *SonglistModule) ReorderSongs(dirid, tid int64, songs []SongRef) (bool, error) {
	items := &qqmusic.JArr{}
	for _, s := range songs {
		*items = append(*items, qqmusic.NewJObj().
			Set("songId", s.SongID).
			Set("songType", ToSonglistWriteType(s.SongType)))
	}
	param := qqmusic.NewJObj().
		Set("dirId", dirid).
		Set("tid", tid).
		Set("v_songPair", items)
	item, err := m.cl.CgiCall("music.musicasset.PlaylistDetailWrite", "SeqSonglist", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return false, err
	}
	data, err := qqmusic.ParseCGIData(item, nil)
	if err != nil {
		return false, err
	}
	return songlistWriteResult(data)
}

// songlistWriteResult 歌单写操作的 retCode 判定（0 = 接受）。
func songlistWriteResult(data json.RawMessage) (bool, error) {
	var raw struct {
		RetCode int64 `json:"retCode"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false, qqmusic.NewDataError("歌单写操作响应解析失败")
	}
	return raw.RetCode == 0, nil
}

// LikeSong 红心收藏（加入 dirid=201 的「我喜欢」）。
func (m *SonglistModule) LikeSong(songs []SongRef) (bool, error) {
	return m.AddSongs(201, 0, songs)
}

// UnlikeSong 取消红心。
func (m *SonglistModule) UnlikeSong(songs []SongRef) (bool, error) {
	return m.DelSongs(201, 0, songs)
}

// Create 新建歌单（重名不会失败，服务端自动加时间戳）。
func (m *SonglistModule) Create(dirname string) (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("dirName", dirname)
	data, err := m.cl.CgiCall("music.musicasset.PlaylistBaseWrite", "AddPlaylist", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// Delete 删除歌单（dirid）。
func (m *SonglistModule) Delete(dirid int64) (json.RawMessage, error) {
	param := qqmusic.NewJObj().Set("dirId", dirid)
	data, err := m.cl.CgiCall("music.musicasset.PlaylistBaseWrite", "DelPlaylist", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(data, nil)
}

// —— 自建歌单重命名（参考 qq-music-api 的 playlistRename.ts）——
//
// 只改名称（EditPlaylist mask=95 会连同简介/封面/标签/可见性一起提交）：
//  1. 从当前账号的 GetPlaylistByUin 清单按 tid 唯一匹配普通自建目录（dirId < 200，
//     dirType 若存在必须为 0，uin 若存在必须是本人），不信任调用方传 dirId；
//  2. 用编辑页的精确读法 uniform_get_Dissinfo(optype=3, tag=1, userinfo=0, pic_dpi=300)
//     读出当前名称/简介/封面/标签/可见性；字段缺失或形状不符就不写（防把隐私默认改成公开）；
//  3. EditPlaylist 原样回送其余设置，只替换 dirNewName；
//  4. 写后再按同一读法确认：名称已变且其他设置一字不差，才算 verified。
//
// 任何写后失败（含写后读回失败/不一致）都必须保留 writeAttempted=true 与
// verification=unconfirmed，且不得重试写入 —— 上游可能已经接受，再发一次就是双重写。

// ErrPlaylistNotOwned 目标 tid 不在当前账号的普通自建歌单清单中（或命中不唯一）。
var ErrPlaylistNotOwned = errors.New("歌单不存在或不属于当前账号")

// PlaylistRenameStage 重命名流程的阶段（决定 HTTP 层错误映射与是否可重试）。
type PlaylistRenameStage string

const (
	RenameStageInput  PlaylistRenameStage = "input"
	RenameStageRead   PlaylistRenameStage = "read"
	RenameStageWrite  PlaylistRenameStage = "write"
	RenameStageVerify PlaylistRenameStage = "verify"
)

// PlaylistRenameError 重命名失败：记录阶段与已知的 tid/dirId，写已发出时标记 unconfirmed。
type PlaylistRenameError struct {
	Stage          PlaylistRenameStage
	WriteAttempted bool
	Tid            int64
	DirID          int64
	Err            error
}

func (e *PlaylistRenameError) Error() string {
	if e == nil || e.Err == nil {
		return "歌单重命名失败"
	}
	return e.Err.Error()
}

func (e *PlaylistRenameError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// PlaylistEditTag 歌单标签 {id,name}；编辑接口回送的是逗号分隔的 id 列表。
type PlaylistEditTag struct {
	ID   int64
	Name string
}

// PlaylistEditValues 编辑页读到的歌单资料（写后回送与校验的基线）。
type PlaylistEditValues struct {
	Title   string
	Desc    string
	PicURL  string
	PicURL2 string
	Tags    []PlaylistEditTag
	DirShow int64
}

// PlaylistRenameResult 重命名成功后的确认结果。
type PlaylistRenameResult struct {
	Tid      int64
	DirID    int64
	Name     string
	Verified bool
}

// Rename 重命名自建歌单（完整读前—写—读后校验流程）。
func (m *SonglistModule) Rename(tid int64, name string) (PlaylistRenameResult, error) {
	result := PlaylistRenameResult{Tid: tid}
	fail := func(stage PlaylistRenameStage, err error) (PlaylistRenameResult, error) {
		return result, &PlaylistRenameError{
			Stage: stage, WriteAttempted: stage == RenameStageWrite || stage == RenameStageVerify,
			Tid: result.Tid, DirID: result.DirID, Err: err,
		}
	}

	cred := m.cl.Credential()
	uin := playlistCredentialMusicID(cred)
	item, err := m.cl.CgiCall("music.musicasset.PlaylistBaseRead", "GetPlaylistByUin",
		qqmusic.NewJObj().Set("uin", uin), qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return fail(RenameStageRead, err)
	}
	ownedRaw, err := qqmusic.ParseCGIData(item, nil)
	if err != nil {
		return fail(RenameStageRead, err)
	}
	dirID, err := ownedPlaylistDirID(ownedRaw, tid, cred)
	if err != nil {
		if errors.Is(err, ErrPlaylistNotOwned) {
			return fail(RenameStageInput, err)
		}
		return fail(RenameStageRead, err)
	}
	result.DirID = dirID

	beforeRaw, err := m.readPlaylistEditInfo(dirID)
	if err != nil {
		return fail(RenameStageRead, err)
	}
	before, err := ParsePlaylistEditValues(beforeRaw, dirID)
	if err != nil {
		return fail(RenameStageRead, err)
	}

	writeItem, err := m.editPlaylist(dirID, name, before)
	if err != nil {
		return fail(RenameStageWrite, err)
	}
	writeData, err := qqmusic.ParseCGIData(writeItem, nil)
	if err != nil {
		return fail(RenameStageWrite, err)
	}
	writeResult, err := playlistEditWriteResult(writeData)
	if err != nil {
		return fail(RenameStageWrite, err)
	}
	if outDir, ok := parsePositiveIntegerRaw(writeResult["dirId"]); !ok || outDir != dirID {
		return fail(RenameStageWrite, qqmusic.NewDataError("重命名歌单响应目标不一致"))
	}
	if outTid, ok := parsePositiveIntegerRaw(writeResult["tid"]); !ok || outTid != tid {
		return fail(RenameStageWrite, qqmusic.NewDataError("重命名歌单响应目标不一致"))
	}

	afterRaw, err := m.readPlaylistEditInfo(dirID)
	if err != nil {
		return fail(RenameStageVerify, err)
	}
	after, err := ParsePlaylistEditValues(afterRaw, dirID)
	if err != nil {
		return fail(RenameStageVerify, err)
	}
	if after.Title != name || after.Desc != before.Desc || after.PicURL != before.PicURL ||
		after.PicURL2 != before.PicURL2 || after.DirShow != before.DirShow ||
		!playlistTagsEqual(after.Tags, before.Tags) {
		return fail(RenameStageVerify, qqmusic.NewDataError("重命名歌单结果未通过校验"))
	}

	result.Name = after.Title
	result.Verified = true
	return result, nil
}

func (m *SonglistModule) readPlaylistEditInfo(dirID int64) (json.RawMessage, error) {
	param := qqmusic.NewJObj().
		Set("dirid", dirID).
		Set("optype", 3).
		Set("tag", 1).
		Set("userinfo", 0).
		Set("pic_dpi", 300)
	item, err := m.cl.CgiCall("music.srfDissInfo.aiDissInfo", "uniform_get_Dissinfo", param,
		qqmusic.CGIOption{RequireLogin: true})
	if err != nil {
		return nil, err
	}
	return qqmusic.ParseCGIData(item, nil)
}

func (m *SonglistModule) editPlaylist(dirID int64, name string, before PlaylistEditValues) (json.RawMessage, error) {
	tagIDs := make([]string, 0, len(before.Tags))
	for _, tag := range before.Tags {
		tagIDs = append(tagIDs, strconv.FormatInt(tag.ID, 10))
	}
	param := qqmusic.NewJObj().
		Set("dirId", dirID).
		Set("mask", 95).
		Set("dirNewName", name).
		Set("dirNewDesc", before.Desc).
		Set("dirNewPicUrl", before.PicURL).
		Set("dirNewPicUrl2", before.PicURL2).
		Set("dirNewtaglist", strings.Join(tagIDs, ",")).
		Set("dirShow", before.DirShow)
	return m.cl.CgiCall("music.musicasset.PlaylistBaseWrite", "EditPlaylist", param,
		qqmusic.CGIOption{RequireLogin: true})
}

// ParsePlaylistEditValues 严格解析 uniform_get_Dissinfo 的 data.dirinfo。
// 非空 picurl2 尚无写后保留实测，直接拒绝写入（返回 invalid-response）。
func ParsePlaylistEditValues(raw json.RawMessage, dirID int64) (PlaylistEditValues, error) {
	var values PlaylistEditValues
	invalid := func() (PlaylistEditValues, error) {
		return PlaylistEditValues{}, qqmusic.NewDataError("歌单编辑信息响应异常")
	}
	root, ok := decodeJSONObject(raw)
	if !ok {
		return invalid()
	}
	dirRaw, ok := root["dirinfo"]
	if !ok {
		return invalid()
	}
	info, ok := decodeJSONObject(dirRaw)
	if !ok {
		return invalid()
	}
	idRaw, ok := info["dirid"]
	if !ok {
		return invalid()
	}
	gotDir, ok := parseJSONIntegerNumber(idRaw)
	if !ok || gotDir != dirID {
		return invalid()
	}
	title, ok := decodeJSONString(info, "title")
	if !ok {
		return invalid()
	}
	desc, ok := decodeJSONString(info, "desc")
	if !ok {
		return invalid()
	}
	picURL, ok := decodeJSONString(info, "picurl")
	if !ok {
		return invalid()
	}
	picURL2, ok := decodeJSONString(info, "picurl2")
	if !ok || picURL2 != "" {
		return invalid()
	}
	dirShowRaw, ok := info["dir_show"]
	if !ok {
		return invalid()
	}
	dirShow, ok := parseJSONIntegerNumber(dirShowRaw)
	if !ok || (dirShow != 1 && dirShow != 2) {
		return invalid()
	}
	tagRaw, ok := info["tag"]
	if !ok {
		return invalid()
	}
	tagItems, ok := decodeJSONArray(tagRaw)
	if !ok || len(tagItems) > 3 {
		return invalid()
	}
	tags := make([]PlaylistEditTag, 0, len(tagItems))
	for _, tagRaw := range tagItems {
		tagObj, ok := decodeJSONObject(tagRaw)
		if !ok {
			return invalid()
		}
		idRaw, ok := tagObj["id"]
		if !ok {
			return invalid()
		}
		id, ok := parsePositiveJSONNumber(idRaw)
		if !ok {
			return invalid()
		}
		tagName, ok := decodeJSONString(tagObj, "name")
		if !ok {
			return invalid()
		}
		tags = append(tags, PlaylistEditTag{ID: id, Name: tagName})
	}
	values = PlaylistEditValues{
		Title: title, Desc: desc, PicURL: picURL, PicURL2: picURL2,
		Tags: tags, DirShow: dirShow,
	}
	return values, nil
}

func playlistTagsEqual(a, b []PlaylistEditTag) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name {
			return false
		}
	}
	return true
}

func playlistEditWriteResult(data json.RawMessage) (map[string]json.RawMessage, error) {
	root, ok := decodeJSONObject(data)
	if !ok {
		return nil, qqmusic.NewDataError("重命名歌单响应解析失败")
	}
	retRaw, ok := root["retCode"]
	if !ok {
		return nil, qqmusic.NewDataError("重命名歌单响应解析失败")
	}
	retCode, ok := parseJSONIntegerNumber(retRaw)
	if !ok || retCode != 0 {
		return nil, qqmusic.NewDataError("重命名歌单未被上游接受")
	}
	resultRaw, ok := root["result"]
	if !ok {
		return nil, qqmusic.NewDataError("重命名歌单响应解析失败")
	}
	result, ok := decodeJSONObject(resultRaw)
	if !ok {
		return nil, qqmusic.NewDataError("重命名歌单响应解析失败")
	}
	return result, nil
}

func playlistCredentialMusicID(c *qqmusic.Credential) string {
	if c == nil {
		return ""
	}
	s := strings.TrimSpace(c.StrMusicID)
	if s != "" && s != "0" {
		return s
	}
	if c.MusicID != 0 {
		return strconv.FormatInt(c.MusicID, 10)
	}
	return s
}

func ownedPlaylistDirID(raw json.RawMessage, tid int64, cred *qqmusic.Credential) (int64, error) {
	root, ok := decodeJSONObject(raw)
	if !ok {
		return 0, qqmusic.NewDataError("自建歌单列表响应格式异常")
	}
	listRaw, ok := root["v_playlist"]
	if !ok {
		return 0, qqmusic.NewDataError("自建歌单列表响应格式异常")
	}
	items, ok := decodeJSONArray(listRaw)
	if !ok {
		return 0, qqmusic.NewDataError("自建歌单列表响应格式异常")
	}
	var match map[string]json.RawMessage
	matches := 0
	for _, itemRaw := range items {
		item, ok := decodeJSONObject(itemRaw)
		if !ok {
			continue
		}
		tidRaw, ok := item["tid"]
		if !ok {
			continue
		}
		itemTid, ok := parsePositiveIntegerRaw(tidRaw)
		if !ok || itemTid != tid {
			continue
		}
		matches++
		match = item
	}
	if matches != 1 || match == nil {
		return 0, ErrPlaylistNotOwned
	}
	dirRaw, ok := match["dirId"]
	if !ok {
		return 0, ErrPlaylistNotOwned
	}
	dirID, ok := parsePositiveIntegerRaw(dirRaw)
	if !ok || dirID >= 200 {
		return 0, ErrPlaylistNotOwned
	}
	if dirTypeRaw, exists := match["dirType"]; exists {
		dirType, ok := parseJSONIntegerNumber(dirTypeRaw)
		if !ok || dirType != 0 {
			return 0, ErrPlaylistNotOwned
		}
	}
	if uinRaw, exists := match["uin"]; exists {
		uin, ok := rawScalarString(uinRaw)
		if !ok {
			return 0, ErrPlaylistNotOwned
		}
		ownIDs := []string{
			playlistCredentialMusicID(cred),
			strconv.FormatInt(cred.MusicID, 10),
			cred.StrMusicID,
		}
		own := false
		for _, id := range ownIDs {
			if id != "" && id == uin {
				own = true
				break
			}
		}
		if !own {
			return 0, ErrPlaylistNotOwned
		}
	}
	return dirID, nil
}

// —— 严格 JSON 解析小工具（字符串/数字/对象/数组各按 JSON 原类型判定）——

func decodeJSONObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

func decodeJSONArray(raw json.RawMessage) ([]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var out []json.RawMessage
	if err := json.Unmarshal(trimmed, &out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

func decodeJSONString(obj map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseJSONIntegerNumber(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] == '"' || trimmed[0] == '{' || trimmed[0] == '[' ||
		trimmed[0] == 't' || trimmed[0] == 'f' || trimmed[0] == 'n' {
		return 0, false
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return 0, false
	}
	if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
		return i, true
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) ||
		f < math.MinInt64 || f > math.MaxInt64 {
		return 0, false
	}
	return int64(f), true
}

func parsePositiveJSONNumber(raw json.RawMessage) (int64, bool) {
	n, ok := parseJSONIntegerNumber(raw)
	if !ok || n <= 0 || n > 9007199254740991 {
		return 0, false
	}
	return n, true
}

func parsePositiveIntegerRaw(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) != nil {
			return 0, false
		}
		if len(s) == 0 || len(s) > 15 {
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
	return parsePositiveJSONNumber(trimmed)
}

func rawScalarString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", false
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) != nil {
			return "", false
		}
		return s, true
	}
	if trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9') {
		var n json.Number
		if json.Unmarshal(trimmed, &n) != nil {
			return "", false
		}
		if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return strconv.FormatInt(i, 10), true
		}
		f, err := strconv.ParseFloat(n.String(), 64)
		if err != nil || f != math.Trunc(f) {
			return "", false
		}
		return strconv.FormatInt(int64(f), 10), true
	}
	return "", false
}

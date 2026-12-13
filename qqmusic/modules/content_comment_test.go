package modules

import (
	"net/http"
	"testing"

	"github.com/team-quaver/typhoeus-go/qqmusic"
)

// TestGetReplyCommentsParamShape 锁定子评论接口的上游形状：
// 完整回复串走 music.globalComment.CommentRead.GetReplyCommentList，
// RootCmId / PageNum（0 基）/ PageSize / RankType 缺一不可。
func TestGetReplyCommentsParamShape(t *testing.T) {
	cap := &cgiCapture{}
	cl, err := qqmusic.NewClient(&qqmusic.Credential{}, "", "", qqmusic.WithHTTPClient(&http.Client{Transport: cap}))
	if err != nil {
		t.Fatal(err)
	}
	m := NewCommentModule(cl)

	if _, err := m.GetReplyComments("1!root**", 2, 10, ""); err != nil {
		t.Fatalf("GetReplyComments: %v", err)
	}
	if cap.module != "music.globalComment.CommentRead" || cap.method != "GetReplyCommentList" {
		t.Fatalf("wrong cgi: %s.%s", cap.module, cap.method)
	}
	if got := cap.param["RootCmId"]; got != "1!root**" {
		t.Fatalf("RootCmId = %v", got)
	}
	// page=2 时上游 PageNum 从 0 数，必须是 1。
	if got := cap.param["PageNum"]; got != float64(1) {
		t.Fatalf("PageNum = %v want 1", got)
	}
	if got := cap.param["PageSize"]; got != float64(10) {
		t.Fatalf("PageSize = %v want 10", got)
	}
	if got := cap.param["RankType"]; got != float64(1) {
		t.Fatalf("RankType = %v want 1", got)
	}
	if got := cap.param["LastRankScore"]; got != "" {
		t.Fatalf("首页 LastRankScore = %v want empty", got)
	}

	// 续页必须同时带 SeqNo 游标与 LastRankScore="0"：只带 SeqNo、RankScore 留空时
	// 上游会把第一页原样再返一遍（实测 3253 条回复的根评论）。
	if _, err := m.GetReplyComments("1!root**", 2, 10, "807601953231798272"); err != nil {
		t.Fatalf("GetReplyComments page2: %v", err)
	}
	if got := cap.param["LastCommentSeqNo"]; got != "807601953231798272" {
		t.Fatalf("LastCommentSeqNo = %v", got)
	}
	if got := cap.param["LastRankScore"]; got != "0" {
		t.Fatalf("续页 LastRankScore = %v want 0", got)
	}
}

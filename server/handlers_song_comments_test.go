package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestLegacySongCommentsDelegatesHot 旧的 /song/{id}/comments 直接转调热评：
// 路径 id、page/num 与 last_seq 游标都要照常透传，不能再维护第二份解析逻辑。
func TestLegacySongCommentsDelegatesHot(t *testing.T) {
	app, capture := newCommentApp(t)
	req := httptest.NewRequest("GET", "/song/456/comments?page=2&num=30&last_seq=abc", nil)
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := capture.param["BizId"]; got != "456" {
		t.Fatalf("BizId = %v", got)
	}
	if got := capture.param["PageNum"]; got != float64(1) {
		t.Fatalf("PageNum = %v want 1", got)
	}
	if got := capture.param["PageSize"]; got != float64(30) {
		t.Fatalf("PageSize = %v want 30", got)
	}
	if got := capture.param["LastCommentSeqNo"]; got != "abc" {
		t.Fatalf("LastCommentSeqNo = %v", got)
	}
}

// TestLegacySongCommentsRequiresSongID 收敛后沿用热评的缺参校验。
func TestLegacySongCommentsRequiresSongID(t *testing.T) {
	app, _ := newCommentApp(t)
	req := httptest.NewRequest("GET", "/song/abc/comments", nil)
	rec := httptest.NewRecorder()
	app.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

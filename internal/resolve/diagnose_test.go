package resolve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wxdl/internal/netutil"
)

// 复现「预览接口只给 errMsg.type、不给任何文字」的情况：
// errMsg 只给 type、不给文字时，错误信息仍要带上可诊断的上下文。
func TestVideoUnavailableWithEmptyMessage(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/weixin/get_parse_result":
			json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{},
				"data": map[string]any{
					"playable_url": srv.URL + "/play?token=TK&eid=EID",
					"wx_export_id": "EID",
				},
			})
		case "/finder-preview/api/feed/get_feed_info":
			json.NewEncoder(w).Encode(map[string]any{
				"errCode": 0,
				"errMsg":  "feed blocked",
				"data": map[string]any{
					"errMsg": map[string]any{"type": 7},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := []string{PreviewHost, PreviewFeedAPI, YuanbaoHost, YuanbaoParseAPI}
	PreviewHost, PreviewFeedAPI = srv.URL, srv.URL+"/finder-preview/api/feed/get_feed_info"
	YuanbaoHost, YuanbaoParseAPI = srv.URL, srv.URL+"/api/weixin/get_parse_result"
	defer func() {
		PreviewHost, PreviewFeedAPI, YuanbaoHost, YuanbaoParseAPI = old[0], old[1], old[2], old[3]
	}()

	client := netutil.NewClient(5*time.Second, false)
	_, err := FetchVideoURL(client, "https://weixin.qq.com/sph/AK4k0nKaAz", "hy_user=u; hy_token=t")
	if err == nil || !IsKind(err, ErrVideoUnavailable) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"type=7", "feed blocked", "errMsg"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息缺少 %q: %s", want, err.Error())
		}
	}
	if strings.TrimSpace(strings.TrimPrefix(err.Error(), "视频不可播放:")) == "" {
		t.Fatal("错误信息不应为空")
	}
}

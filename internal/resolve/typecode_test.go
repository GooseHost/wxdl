package resolve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"wxdl/internal/netutil"
)

func TestErrMsgIndicatesFailure(t *testing.T) {
	cases := []struct {
		name string
		msg  map[string]any
		want bool
	}{
		{"type=0 是正常不是错误", map[string]any{"type": 0}, false},
		{"type=0 字符串", map[string]any{"type": "0"}, false},
		{"空 map", map[string]any{}, false},
		{"type 为 nil", map[string]any{"type": nil}, false},
		{"type=7 是错误", map[string]any{"type": 7}, true},
		{"有标题", map[string]any{"type": 0, "title": "<b>已删除</b>"}, true},
		{"有内容", map[string]any{"type": 0, "content": "仅好友可见"}, true},
		{"type 是异常字符串", map[string]any{"type": "blocked"}, true},
	}
	for _, c := range cases {
		if got := errMsgIndicatesFailure(c.msg); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// 回归：预览接口返回 errMsg={"type":0} 时应当正常拿到视频地址，不能误判为不可播放。
func TestTypeZeroReturnsVideoURL(t *testing.T) {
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
				"data": map[string]any{
					"errMsg": map[string]any{"type": 0},
					"feedInfo": map[string]any{
						"h264VideoInfo": map[string]any{"videoUrl": srv.URL + "/real.mp4"},
					},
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
	url, err := FetchVideoURL(client, "https://weixin.qq.com/sph/AK4k0nKaAz", "hy_user=u; hy_token=t")
	if err != nil {
		t.Fatalf("type=0 不应报错: %v", err)
	}
	if url != srv.URL+"/real.mp4" {
		t.Fatalf("url = %q", url)
	}
}

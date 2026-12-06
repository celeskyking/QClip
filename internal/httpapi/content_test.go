package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInlineMediaMime(t *testing.T) {
	cases := map[string]bool{
		"audio/wav":                 true,
		"audio/mp4":                 true,
		"video/mp4":                 true,
		"video/quicktime":           true,
		"VIDEO/MP4; codecs=avc1":    true,
		" audio/aiff ":              true,
		"image/png":                 false,
		"application/octet-stream":  false,
		"text/plain":                false,
		"application/pdf":           false,
		"":                          false,
		"video":                     false,
		"audio":                     false,
		"multipart/x-mixed-replace": false,
	}
	for in, want := range cases {
		if got := inlineMediaMime(in); got != want {
			t.Errorf("inlineMediaMime(%q) = %v, want %v", in, got, want)
		}
	}
}

// 播放器依赖 <video>/<audio> 子资源请求，CSP 必须显式放行 media-src，
// 否则 default-src 'none' 会把媒体请求拒掉。
func TestCSPAllowsMedia(t *testing.T) {
	s := &Server{}
	h := s.withCommon(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))

	csp := rr.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "media-src 'self'") {
		t.Fatalf("CSP does not allow same-origin media: %q", csp)
	}
}

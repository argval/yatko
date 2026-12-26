package middleware

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// Uses a raw connection because Go's HTTP client hides a body sent after HEAD.
func TestHeadAsGetMatchesGetWithoutBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/dl/:owner/:repo", func(c *gin.Context) { c.Redirect(http.StatusFound, "https://example.com/file.zip") })
	srv := httptest.NewServer(HeadAsGet(r))
	defer srv.Close()

	for path, want := range map[string]int{"/dl/a/b": http.StatusFound, "/nope": http.StatusNotFound} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, "HEAD "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(conn)
		if err != nil {
			t.Fatal(err)
		}
		if _, body, _ := strings.Cut(string(raw), "\r\n\r\n"); body != "" {
			t.Errorf("HEAD %s sent a body: %q", path, body)
		}
		res, err := http.ReadResponse(bufio.NewReader(strings.NewReader(string(raw))), &http.Request{Method: http.MethodHead})
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Errorf("HEAD %s = %d, want %d", path, res.StatusCode, want)
		}
		if want == http.StatusFound && res.Header.Get("Location") != "https://example.com/file.zip" {
			t.Errorf("HEAD %s Location = %q", path, res.Header.Get("Location"))
		}
	}
}

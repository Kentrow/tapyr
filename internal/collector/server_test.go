package collector

import (
	"net/http"
	"testing"
)

// TestServerTimeouts checks that idle connections and slow headers do not
// hold the server, and that nothing cuts the event stream.
func TestServerTimeouts(t *testing.T) {
	srv := newServer(http.NotFoundHandler())
	if srv.ReadHeaderTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Errorf("timeouts: headers %s, idle %s", srv.ReadHeaderTimeout, srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 || srv.ReadTimeout != 0 {
		t.Errorf("a timeout cuts the event stream: write %s, read %s", srv.WriteTimeout, srv.ReadTimeout)
	}
}

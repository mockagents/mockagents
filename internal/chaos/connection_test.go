package chaos

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// Both faults must end a real connection without a response, and a reset must
// be distinguishable from an orderly close.
func TestConnectionFaultsOnARealSocket(t *testing.T) {
	for name, fault := range map[string]func(http.ResponseWriter) bool{"disconnect": DisconnectHTTP, "reset": ResetHTTP} {
		t.Run(name, func(t *testing.T) {
			handled := make(chan bool, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { handled <- fault(w) }))
			defer srv.Close()
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(conn)
			if !<-handled {
				t.Error("fault reported it could not take over the connection")
			}
			if len(body) != 0 {
				t.Errorf("client received %q", body)
			}
			if name == "disconnect" && err != nil {
				t.Errorf("disconnect: %v, want a clean EOF", err)
			}
			// The errno for a reset differs by platform; what matters is that the
			// read failed at once instead of ending cleanly or timing out.
			if name == "reset" && (err == nil || errors.Is(err, os.ErrDeadlineExceeded)) {
				t.Errorf("reset: %v, want a connection error", err)
			}
		})
	}
}

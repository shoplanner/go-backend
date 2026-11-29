package shoplannerctl_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"go-backend/internal/shoplannerctl"
)

// lineWriter counts complete lines and cancels once it has seen want of them.
type lineWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	want   int
	cancel context.CancelFunc
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	if strings.Count(w.buf.String(), "\n") >= w.want {
		w.cancel()
	}
	return n, err
}

func (w *lineWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

type wsServer struct {
	*httptest.Server
	gotAuth chan string
	gotPath chan string
}

func newWSServer(t *testing.T, serve func(conn *websocket.Conn, done <-chan struct{})) *wsServer {
	t.Helper()
	done := make(chan struct{})
	s := &wsServer{gotAuth: make(chan string, 1), gotPath: make(chan string, 1)}
	upgrader := websocket.Upgrader{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.gotAuth <- r.Header.Get("Auth")
		s.gotPath <- r.URL.Path
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		serve(conn, done)
	}))
	t.Cleanup(func() {
		close(done)
		s.Close()
	})
	return s
}

func TestWatch_StreamsEventsWithAuthHeader(t *testing.T) {
	srv := newWSServer(t, func(conn *websocket.Conn, done <-chan struct{}) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"a"}`+"\n"))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"b"}`))
		<-done
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := &lineWriter{want: 2, cancel: cancel}

	err := shoplannerctl.Watch(ctx, srv.URL+"/api/v1", "list-1", "t", out)
	require.NoError(t, err)
	require.NotErrorIs(t, ctx.Err(), context.DeadlineExceeded)

	require.Equal(t, "Bearer t", <-srv.gotAuth)
	require.Equal(t, "/api/v1/lists/list-1/ws", <-srv.gotPath)
	require.Equal(t, "{\"type\":\"a\"}\n{\"type\":\"b\"}\n", out.String())
}

func TestWatch_ServerClose_ReturnsError(t *testing.T) {
	srv := newWSServer(t, func(conn *websocket.Conn, _ <-chan struct{}) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"a"}`))
		_ = conn.WriteMessage(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "list deleted"))
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer

	err := shoplannerctl.Watch(ctx, srv.URL+"/api/v1", "list-1", "t", &out)
	require.ErrorIs(t, err, shoplannerctl.ErrConnectionClosed)
	require.NoError(t, ctx.Err(), "Watch must return on server close, not wait for the context")
	require.Equal(t, "{\"type\":\"a\"}\n", out.String())
}

func TestWatch_ServerDrop_ReturnsError(t *testing.T) {
	srv := newWSServer(t, func(conn *websocket.Conn, _ <-chan struct{}) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"a"}`))
		_ = conn.NetConn().Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := shoplannerctl.Watch(ctx, srv.URL+"/api/v1", "list-1", "t", &bytes.Buffer{})
	require.ErrorIs(t, err, shoplannerctl.ErrConnectionClosed)
	require.NoError(t, ctx.Err())
}

func TestWatch_Unauthorized_ReturnsSentinel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := shoplannerctl.Watch(context.Background(), srv.URL+"/api/v1", "list-1", "stale", &bytes.Buffer{})
	require.ErrorIs(t, err, shoplannerctl.ErrUnauthorized)
}

func TestWatch_UnsupportedScheme(t *testing.T) {
	err := shoplannerctl.Watch(context.Background(), "ftp://host/api/v1", "list-1", "t", &bytes.Buffer{})
	require.ErrorIs(t, err, shoplannerctl.ErrUnsupportedScheme)
}

package shoplannerctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var (
	// ErrConnectionClosed is returned when the server ends the event stream (list deleted, server restart).
	ErrConnectionClosed = errors.New("server closed the event stream")
	// ErrUnauthorized is returned when the server refuses the token during the WebSocket handshake.
	ErrUnauthorized = errors.New("server rejected the token")
	// ErrUnsupportedScheme is returned for a base URL that is neither http(s) nor ws(s).
	ErrUnsupportedScheme = errors.New("unsupported base URL scheme")
)

const closeTimeout = time.Second

// Watch streams the events of one product list to out, one text message per line, until ctx is cancelled
// (returns nil) or the connection ends (returns an error wrapping ErrConnectionClosed). It dials
// ws(s)://<baseURL>/lists/<listID>/ws with the header "Auth: Bearer <token>".
func Watch(ctx context.Context, baseURL, listID, token string, out io.Writer) error {
	endpoint, err := eventsURL(baseURL, listID)
	if err != nil {
		return err
	}

	header := http.Header{"Auth": []string{"Bearer " + token}}

	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, endpoint, header)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}

	if err != nil {
		return dialError(ctx, endpoint, resp, err)
	}

	defer func() { _ = conn.Close() }()

	stop := context.AfterFunc(ctx, func() {
		msg := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
		_ = conn.WriteControl(websocket.CloseMessage, msg, time.Now().Add(closeTimeout))
		_ = conn.Close()
	})
	defer stop()

	for {
		kind, msg, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("%w: %w", ErrConnectionClosed, err)
		}

		if kind != websocket.TextMessage {
			continue
		}

		if _, err := fmt.Fprintf(out, "%s\n", bytes.TrimRight(msg, "\r\n")); err != nil {
			return fmt.Errorf("write event: %w", err)
		}
	}
}

func dialError(ctx context.Context, endpoint string, resp *http.Response, err error) error {
	switch {
	case ctx.Err() != nil:
		return nil
	case resp != nil && resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: %s answered %s", ErrUnauthorized, endpoint, resp.Status)
	case resp != nil:
		return fmt.Errorf("dial %s: %w (%s)", endpoint, err, resp.Status)
	default:
		return fmt.Errorf("dial %s: %w", endpoint, err)
	}
}

func eventsURL(baseURL, listID string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", fmt.Errorf("parse base URL: %w", err)
	}

	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedScheme, u.Scheme)
	}

	rawPath := strings.TrimRight(u.EscapedPath(), "/") + "/lists/" + url.PathEscape(listID) + "/ws"

	path, err := url.PathUnescape(rawPath)
	if err != nil {
		return "", fmt.Errorf("build events path: %w", err)
	}

	u.Path, u.RawPath = path, rawPath

	return u.String(), nil
}

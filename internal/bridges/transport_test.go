package bridges

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func socketFixture(t *testing.T, handler Handler) (*Connection, *websocket.Conn) {
	t.Helper()
	hub := New()
	accepted := make(chan *Connection, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.Serve(w, r, "synthetic", func(context.Context) error { return nil }, func(c *Connection) Handler { accepted <- c; return handler })
	}))
	t.Cleanup(server.Close)
	t.Cleanup(hub.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.CloseNow() })
	select {
	case connection := <-accepted:
		return connection, client
	case <-ctx.Done():
		t.Fatal("connection not accepted")
		return nil, nil
	}
}
func sendMessage(t *testing.T, c *websocket.Conn, body message) {
	t.Helper()
	body.JSONRPC = "2.0"
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
}
func readMessage(t *testing.T, c *websocket.Conn) message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, raw, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var body message
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestRequestCancellationAndInternalErrorRedaction(t *testing.T) {
	started := make(chan struct{}, 1)
	_, client := socketFixture(t, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method == "wait" {
			started <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, errors.New("private-dsn-or-secret")
	})
	sendMessage(t, client, message{ID: json.RawMessage(`"waiting"`), Method: "wait", Params: json.RawMessage(`{}`)})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}
	sendMessage(t, client, message{Method: "$/cancelRequest", Params: json.RawMessage(`{"id":"waiting"}`)})
	response := readMessage(t, client)
	if response.Error == nil || response.Error.Code != "cancelled" {
		t.Fatal("request not cancelled", response.Error)
	}
	sendMessage(t, client, message{ID: json.RawMessage(`2`), Method: "fail", Params: json.RawMessage(`{}`)})
	response = readMessage(t, client)
	raw, _ := json.Marshal(response)
	if response.Error == nil || strings.Contains(string(raw), "private-dsn") {
		t.Fatal("internal error escaped")
	}
}

func TestHostCallbackRoundTripCancellationAndDisconnect(t *testing.T) {
	server, client := socketFixture(t, func(context.Context, string, json.RawMessage) (any, error) { return nil, nil })
	result := make(chan json.RawMessage, 1)
	errCh := make(chan error, 1)
	go func() {
		raw, err := server.Call(context.Background(), "host.test", map[string]string{"value": "synthetic"})
		result <- raw
		errCh <- err
	}()
	request := readMessage(t, client)
	if request.Method != "host.test" || !validID(request.ID) {
		t.Fatal("callback request")
	}
	sendMessage(t, client, message{ID: request.ID, Result: json.RawMessage(`{"accepted":true}`)})
	select {
	case raw := <-result:
		if string(raw) != `{"accepted":true}` {
			t.Fatal("callback result")
		}
	case <-time.After(time.Second):
		t.Fatal("callback hung")
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _, err := server.Call(ctx, "host.wait", nil); errCh <- err }()
	request = readMessage(t, client)
	cancel()
	notification := readMessage(t, client)
	if notification.Method != "host.cancel" || !strings.Contains(string(notification.Params), string(request.ID)) {
		t.Fatal("host cancellation missing")
	}
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatal("callback cancellation lost", err)
	}
	go func() { _, err := server.Call(context.Background(), "host.disconnect", nil); errCh <- err }()
	_ = readMessage(t, client)
	client.CloseNow()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("disconnect invented result")
		}
	case <-time.After(time.Second):
		t.Fatal("disconnected callback hung")
	}
}

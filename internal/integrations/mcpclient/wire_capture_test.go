package mcpclient

import (
	"strings"
	"sync"
	"testing"
)

func TestWireCaptureRequiresMatchingRequestIDAndRetiresOnce(t *testing.T) {
	capture := newWireCapture()
	capture.request([]byte(`{"id":1,"method":"tools/call"}`))
	capture.response([]byte(`{"id":"1","result":{"wrong":true}}`))
	if _, ok := capture.take("tools/call"); ok {
		t.Fatal("string ID substituted for numeric ID")
	}
	capture.response([]byte(`{"id":1,"error":null,"result":{"id":9007199254740993}}`))
	value, ok := capture.take("tools/call")
	if !ok || string(value) != `{"id":9007199254740993}` {
		t.Fatal("raw value changed", string(value))
	}
	capture.response([]byte(`{"id":1,"result":{"replayed":true}}`))
	if _, ok := capture.take("tools/call"); ok {
		t.Fatal("response replay reused retired request")
	}
	if _, ok := newWireCapture().take("tools/call"); ok {
		t.Fatal("another session inherited result")
	}
	capture.request([]byte(`{"id":"a","method":"tools/call"}`))
	capture.response([]byte(`{"id":"\u0061","result":{"matched":true}}`))
	if _, ok := capture.take("tools/call"); !ok {
		t.Fatal("equivalent escaped string ID was lost")
	}
}

func TestWireObserversHandleEveryByteBoundaryAndSSELineEnding(t *testing.T) {
	for _, ending := range []string{"\n", "\r", "\r\n"} {
		capture := newWireCapture()
		capture.request([]byte(`{"id":1,"method":"tools/list"}`))
		observer := sseFrames{emit: capture.response}
		message := ": comment" + ending + "data: {\"id\":1," + ending + "data: \"result\":{\"number\":9007199254740993,\"text\":\"中文 } \\\"\"}}" + ending + ending
		for _, value := range []byte(message) {
			observer.feed([]byte{value})
		}
		value, ok := capture.take("tools/list")
		if !ok || !strings.Contains(string(value), "9007199254740993") || !strings.Contains(string(value), "中文") {
			t.Fatal("split SSE result lost", ending, string(value))
		}
	}
	capture := newWireCapture()
	capture.request([]byte(`{"id":1,"method":"tools/call"}`))
	observer := jsonFrames{emit: capture.response}
	for _, value := range []byte(`{"id":1,"result":{"text":"braces } [ and escaped \\"}}`) {
		observer.feed([]byte{value})
	}
	if _, ok := capture.take("tools/call"); !ok {
		t.Fatal("split JSON result lost")
	}
}

func TestWireCaptureBoundsMemoryAndDoesNotFallbackToRoundedResult(t *testing.T) {
	capture := newWireCapture()
	capture.request([]byte(`{"id":1,"method":"tools/call"}`))
	observer := jsonFrames{emit: capture.response}
	observer.feed([]byte(`{"id":1,"result":{"large":"` + strings.Repeat("x", FrameLimit) + `"}}`))
	if _, ok := capture.take("tools/call"); ok {
		t.Fatal("oversize result retained")
	}
	if len(observer.buffer) > FrameLimit {
		t.Fatal("unbounded observer memory")
	}
}

func TestWireCaptureConcurrentIndependentResponses(t *testing.T) {
	capture := newWireCapture()
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			capture.request([]byte(`{"id":"` + id + `","method":"tools/call"}`))
			capture.response([]byte(`{"id":"` + id + `","result":{"id":"` + id + `"}}`))
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for range 8 {
		value, ok := capture.take("tools/call")
		if !ok || seen[string(value)] {
			t.Fatal("missing or duplicate result")
		}
		seen[string(value)] = true
	}
}

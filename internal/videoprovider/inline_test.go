package videoprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type collectingInline struct {
	values       []string
	err          error
	encodedBytes int64
}

type finalErrorReader struct{ input io.Reader }

func (r finalErrorReader) Read(p []byte) (int, error) {
	n, e := r.input.Read(p)
	if e == io.EOF {
		return n, io.ErrUnexpectedEOF
	}
	return n, e
}
func TestInlineFullValueBeforeReadFailureKeepsSelectedFact(t *testing.T) {
	sink := &collectingInline{}
	body := `{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"data:video/mp4;base64,QUJD"}]}}`
	c, _ := NewClient(AutoDL, "https://provider.example", roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(finalErrorReader{strings.NewReader(body)})}, nil
	}))
	o, e := c.WithInlineSink(sink).Poll(context.Background(), access(), "task")
	if e == nil {
		t.Fatal("stream error lost")
	}
	if _, ok := o.InlineResult(); !ok {
		t.Fatal("complete positive result lost")
	}
}
func TestInlineTransportFailureStillUsesSourceReadOnlyZealmanRecovery(t *testing.T) {
	calls := []string{}
	c, _ := NewClient(Zealman, "https://provider.example", roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		var body io.Reader
		if len(calls) == 1 {
			body = finalErrorReader{strings.NewReader(`{"pending":`)}
		} else {
			body = strings.NewReader(`{"task":{"results":[{"type":"video","url":"https://cdn.example/confirmed.mp4"}]}}`)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	}))
	o, e := c.WithInlineSink(&collectingInline{}).Poll(context.Background(), access(), "task")
	if e != nil || o.State() != "completed" || len(calls) != 2 || calls[0] != "/api/workflow/result" || calls[1] != "/api/tasks/task" {
		t.Fatal("transport failure lost Source GET-only recovery", e, calls)
	}
}
func TestInlineRejectedZealmanCandidateStopsFinitePoll(t *testing.T) {
	calls := 0
	c, _ := NewClient(Zealman, "https://provider.example", roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":[{"type":"video","url":"data:video/mp4;base64,QUJD"}]}`))}, nil
	}))
	o, e := c.WithInlineSink(&collectingInline{err: errors.New("invalid candidate")}).Poll(context.Background(), access(), "task")
	if e == nil || calls != 1 || o.State() != "unknown" {
		t.Fatal("rejected candidate became success or triggered more GETs")
	}
}
func TestInlineCandidateCountBudget(t *testing.T) {
	for _, count := range []int{16, 17} {
		sink := &collectingInline{}
		items := strings.TrimSuffix(strings.Repeat(`{"url":"data:video/mp4;base64,QUJD","type":"video"},`, count), ",")
		m, e := readInlineResponse(context.Background(), strings.NewReader(`{"results":[`+items+`]}`), sink)
		if count == 16 && (e != nil || m == nil) {
			t.Fatal("exact candidate budget rejected")
		}
		if count == 17 && (e == nil || m != nil || len(sink.values) != 16) {
			t.Fatal("candidate budget not bounded")
		}
	}
}

type slowInlineReader struct {
	ctx   context.Context
	delay time.Duration
}

func (r slowInlineReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	case <-time.After(r.delay):
		p[0] = 'A'
		return 1, nil
	}
}
func (slowInlineReader) Close() error { return nil }
func TestInlineTimeoutIsPerIOAndHonorsCallerCancellation(t *testing.T) {
	ctx, cancel, timer := inlineContext(context.Background(), 50*time.Millisecond)
	defer cancel()
	timer.Stop()
	body := &idleInlineBody{slowInlineReader{ctx, 10 * time.Millisecond}, timer, 50 * time.Millisecond}
	var buf [1]byte
	for i := 0; i < 8; i++ {
		if _, e := body.Read(buf[:]); e != nil {
			t.Fatal("total duration treated as I/O timeout")
		}
	}
	time.Sleep(70 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("processing time treated as body read timeout")
	}
	body.ReadCloser = slowInlineReader{ctx, time.Second}
	if _, e := body.Read(buf[:]); e == nil || ctx.Err() == nil {
		t.Fatal("stalled body not cancelled")
	}
}

type retainedInline struct{ summary InlineSummary }

func (r retainedInline) Summary() InlineSummary { return r.summary }
func (s *collectingInline) RetainInline(ctx context.Context, r io.Reader) (InlineRetention, error) {
	raw, e := io.ReadAll(r)
	s.values = append(s.values, string(raw))
	sum := sha256.Sum256(raw)
	return retainedInline{InlineSummary{SourceSHA256: hex.EncodeToString(sum[:]), EncodedBytes: s.encodedBytes, Complete: e == nil && s.err == nil}}, s.err
}

func TestInlineSelectionStatusLateAndJSONEscapes(t *testing.T) {
	for _, kind := range []string{AutoDL, Zealman} {
		t.Run(kind, func(t *testing.T) {
			sink := &collectingInline{}
			body := `{"results":[{"url":"data:video/mp4;base64,QUJD","type":"image"},{"url":"d\u0061ta:application\/octet-stream;base64,Q\u0055JD","type":"video"},{"url":"data:video/mp4;base64,REVG","type":"video"}],"status":"completed"}`
			if kind == AutoDL {
				body = `{"data":` + body + `,"code":"success"}`
			}
			c, e := NewClient(kind, "https://provider.example", roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			if e != nil {
				t.Fatal(e)
			}
			o, e := c.WithInlineSink(sink).Poll(context.Background(), access(), "task")
			if e != nil || o.State() != "completed" {
				t.Fatal("missing selected completed result", e)
			}
			result, ok := o.InlineResult()
			if !ok {
				t.Fatal("missing private capability")
			}
			selected := ""
			result.Use(func(r InlineRetention) error { selected = r.Summary().SourceSHA256; return nil })
			sum := sha256.Sum256([]byte("data:application/octet-stream;base64,QUJD"))
			if selected != hex.EncodeToString(sum[:]) || len(sink.values) != 3 {
				t.Fatal("wrong candidate selection")
			}
			raw, e := o.PrivateJSON()
			if e != nil || strings.Contains(string(raw), "data:") || len(raw) > 2048 {
				t.Fatal("media leaked into observation")
			}
			if _, e = json.Marshal(result); e == nil || strings.Contains(fmt.Sprintf("%+v", result), "QUJD") {
				t.Fatal("capability serialized")
			}
			if c.inline != nil {
				t.Fatal("WithInlineSink changed shared client")
			}
		})
	}
}
func TestInlineMalformedMetadataNeverMintsCapability(t *testing.T) {
	for _, body := range []string{
		`{"results":[{"url":"data:video/mp4;base64,QUJD","type":"video"}],"status":"completed"`,
		`{"results":[{"url":"data:video/mp4;base64,QUJD","type":"video"}],"status":"completed","status":"completed"}`,
		`{"results":[{"url":"data:video/mp4;base64,QUJD","type":"video"}]} trailing`,
	} {
		sink := &collectingInline{}
		m, e := readInlineResponse(context.Background(), strings.NewReader(body), sink)
		if e == nil || m != nil || len(sink.values) != 1 {
			t.Fatal("unconfirmed JSON adopted or candidate lost")
		}
	}
}
func TestInlineCandidateErrorAndOrdinaryLimits(t *testing.T) {
	sink := &collectingInline{err: errors.New("private failure")}
	m, e := readInlineResponse(context.Background(), strings.NewReader(`{"results":[{"url":"data:video/mp4;base64,QUJD","type":"video"}]}`), sink)
	if e != nil {
		t.Fatal(e)
	}
	o := Observation{}
	if o.setResult(videoResult(m)) {
		t.Fatal("errored retention published")
	}
	if _, ok := o.InlineResult(); ok {
		t.Fatal("errored capability")
	}
	for _, body := range []string{`{"x":"` + strings.Repeat("a", 2<<20) + `"}`, `{"results":[{"url":"https://host/` + strings.Repeat("a", 16384) + `"}]}`} {
		if _, e = readInlineResponse(context.Background(), strings.NewReader(body), &collectingInline{}); e == nil {
			t.Fatal("ordinary limits widened")
		}
	}
}
func TestInlineLateAuthorizationPreservesSelectedFact(t *testing.T) {
	revoked := false
	sink := &collectingInline{}
	c, _ := NewClient(AutoDL, "https://provider.example", roundTripFunc(func(*http.Request) (*http.Response, error) {
		revoked = true
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"data:video/mp4;base64,QUJD"}]}}`))}, nil
	}))
	a := access()
	a.Authorize = func(context.Context) error {
		if revoked {
			return errors.New("revoked")
		}
		return nil
	}
	o, e := c.WithInlineSink(sink).Poll(context.Background(), a, "task")
	if e == nil {
		t.Fatal("late revoke ignored")
	}
	if _, ok := o.InlineResult(); !ok {
		t.Fatal("positive fact discarded")
	}
}

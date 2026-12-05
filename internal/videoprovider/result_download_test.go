package videoprovider

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var resultVideo = []byte("\x00\x00\x00\x18ftypmp42fixture-video-data")

func resultFixture(t *testing.T, handler http.HandlerFunc) (*ResultTransport, *httptest.Server) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "synthetic result fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"result.example", "other.example", "xn--fiqs8s.example"}, IPAddresses: []net.IP{net.ParseIP("1.1.1.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	certificate, e := x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	tr := NewResultTransport()
	tr.roots = roots
	tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	tr.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !strings.HasPrefix(address, "8.8.8.8:") && !strings.HasPrefix(address, "1.1.1.1:") {
			t.Error("dial did not use checked public IP")
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	return tr, server
}
func downloadOptions(tr ResultRoundTripper, max int64) DownloadOptions {
	return DownloadOptions{MaxBytes: max, ExpectedKind: "video", Transport: tr, Authorize: func(context.Context) error { return nil }}
}
func hashBytes(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func assertDownloadFault(t *testing.T, e error, code string) {
	t.Helper()
	var f *DownloadFault
	if !errors.As(e, &f) || f.Code != code {
		t.Fatalf("unexpected safe download fault: %v", e)
	}
}
func TestResultDownloadPinnedTLSStreamingAndPrivacy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	var lookups, dials, calls atomic.Int32
	tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "result.example" || r.TLS.ServerName != "result.example" {
			t.Error("Host/TLS SNI not preserved")
		}
		for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Referer"} {
			if r.Header.Get(h) != "" {
				t.Error("credential leaked on result GET")
			}
		}
		w.Header().Set("Content-Type", "video/mp4; charset=binary")
		w.Write(resultVideo)
	})
	oldDial := tr.dial
	tr.dial = func(ctx context.Context, n, a string) (net.Conn, error) { dials.Add(1); return oldDial(ctx, n, a) }
	tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		if lookups.Add(1) > 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	var output bytes.Buffer
	r, e := DownloadResult(context.Background(), "https://result.example/result?private-signed-token=fixture", &output, downloadOptions(tr, int64(len(resultVideo))))
	if e != nil {
		t.Fatal(e)
	}
	if !r.Successful() || !bytes.Equal(output.Bytes(), resultVideo) || r.facts.ReadSHA256 != hashBytes(resultVideo) || r.facts.WrittenSHA256 != hashBytes(resultVideo) || r.facts.Kind != "video" || r.facts.MIME != "video/mp4" {
		t.Fatal("inaccurate complete byte receipt")
	}
	if lookups.Load() != 1 || dials.Load() != 1 || calls.Load() != 1 {
		t.Fatal("DNS re-resolved, replayed, or retried")
	}
	if raw, e := json.Marshal(r); e == nil {
		t.Fatalf("private receipt leaked: %s", raw)
	}
	if strings.Contains(fmt.Sprintf("%#v", r), "private-signed-token") {
		t.Fatal("fmt leaked URL")
	}
	private, _ := r.PrivateJSON()
	if !bytes.Contains(private, []byte("private-signed-token")) {
		t.Fatal("private observation lost")
	}
}
func TestResultCancellationInterruptsLiveStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(200)
		w.Write(resultVideo)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	written := make(chan struct{}, 1)
	var b bytes.Buffer
	writer := writerFunc(func(p []byte) (int, error) {
		n, e := b.Write(p)
		select {
		case written <- struct{}{}:
		default:
		}
		return n, e
	})
	done := make(chan struct{})
	var receipt DownloadReceipt
	var downloadErr error
	go func() {
		defer close(done)
		receipt, downloadErr = DownloadResult(ctx, "https://result.example/stream", writer, downloadOptions(tr, 1<<20))
	}()
	select {
	case <-written:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not produce first private bytes")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not interrupt live stream")
	}
	assertDownloadFault(t, downloadErr, "download_cancelled")
	if receipt.Successful() || receipt.facts.StreamComplete || receipt.facts.WrittenBytes != int64(len(resultVideo)) || receipt.facts.WrittenSHA256 != hashBytes(b.Bytes()) {
		t.Fatal("cancel lost stream prefix or claimed complete")
	}
}

type testResultRoundTripper struct{ roundTripFunc }

func (testResultRoundTripper) resultDownloadTransport() {}

type closeErrorBody struct{ io.Reader }

func (closeErrorBody) Close() error { return errors.New("private-file-secret") }
func TestResultCloseFailureKeepsFactsButNeverVerifies(t *testing.T) {
	tr := testResultRoundTripper{roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"video/mp4"}}, Body: closeErrorBody{bytes.NewReader(resultVideo)}, Request: r}, nil
	})}
	var b bytes.Buffer
	receipt, e := DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, 1<<20))
	assertDownloadFault(t, e, "download_close_unconfirmed")
	if !receipt.facts.StreamComplete || !receipt.facts.MediaValid || receipt.Successful() || receipt.facts.WrittenSHA256 != hashBytes(resultVideo) {
		t.Fatal("close failure lost facts or claimed successful publication")
	}
}
func TestResultRedirectLimitsAndEveryHopChecks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hops     int
		location string
		want     string
	}{{"four-allowed", 4, "", ""}, {"five-refused", 5, "", "redirect_limit"}, {"private-literal", 1, "https://127.0.0.1/private", "nonpublic_result_address"}, {"http-refused", 1, "http://result.example/file", "invalid_result_url"}, {"userinfo-refused", 1, "https://user:secret@result.example/file", "invalid_result_url"}, {"missing", 1, "missing", "redirect_missing_location"}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, lookups atomic.Int32
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				n := int(calls.Add(1))
				if n <= tc.hops {
					if tc.location == "" {
						w.Header().Set("Location", fmt.Sprintf("/next%d", n))
					} else if tc.location != "missing" {
						w.Header().Set("Location", tc.location)
					}
					w.WriteHeader(302)
					return
				}
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(resultVideo)
			})
			tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				lookups.Add(1)
				return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
			}
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/start", &b, downloadOptions(tr, 1<<20))
			if tc.want == "" {
				if e != nil || !r.Successful() || calls.Load() != 5 || lookups.Load() != 5 {
					t.Fatal("valid redirect chain failed")
				}
			} else {
				assertDownloadFault(t, e, tc.want)
				if r.Successful() || b.Len() != 0 {
					t.Fatal("invalid redirect published content")
				}
				if tc.name == "five-refused" && calls.Load() != 5 {
					t.Fatal("wrong redirect cap")
				}
			}
		})
	}
}
func TestResultSourceNonAutomatic3xxRedirect(t *testing.T) {
	for _, status := range []int{300, 304, 305, 399} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("Location", "/actual")
					w.WriteHeader(status)
					return
				}
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(resultVideo)
			})
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, 1<<20))
			if e != nil || !r.Successful() || calls.Load() != 2 {
				t.Fatalf("source 3xx redirect rejected: %v", e)
			}
		})
	}
}
func TestResultStreamDisconnectCancelAndLateRevoke(t *testing.T) {
	t.Run("disconnect", func(t *testing.T) {
		tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", fmt.Sprint(len(resultVideo)+100))
			w.Write(resultVideo)
		})
		var b bytes.Buffer
		r, e := DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, 1<<20))
		assertDownloadFault(t, e, "download_stream_unconfirmed")
		if r.Successful() || r.facts.ReadBytes != int64(len(resultVideo)) || r.facts.WrittenSHA256 != hashBytes(b.Bytes()) || !bytes.Equal(b.Bytes(), resultVideo) {
			t.Fatal("disconnect lost partial receipt")
		}
	})
	for _, cancelTask := range []bool{false, true} {
		t.Run(fmt.Sprintf("late-%v", cancelTask), func(t *testing.T) {
			var revoked atomic.Bool
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(resultVideo)
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			options := downloadOptions(tr, 1<<20)
			options.Authorize = func(context.Context) error {
				if revoked.Load() {
					return errors.New("private-key")
				}
				return nil
			}
			var b bytes.Buffer
			writer := writerFunc(func(p []byte) (int, error) {
				n, e := b.Write(p)
				if cancelTask {
					cancel()
				} else {
					revoked.Store(true)
				}
				return n, e
			})
			r, e := DownloadResult(ctx, "https://result.example/file", writer, options)
			if cancelTask {
				assertDownloadFault(t, e, "download_cancelled")
			} else {
				assertDownloadFault(t, e, "authorization_revoked")
			}
			if r.Successful() || r.facts.Authorized || r.facts.WrittenBytes != int64(b.Len()) || r.facts.WrittenSHA256 != hashBytes(b.Bytes()) || b.Len() == 0 {
				t.Fatal("late cancellation discarded actual bytes or authorized publication")
			}
		})
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
func TestResultLimitsInvalidMediaAndShortWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		max     int64
		body    []byte
		mime    string
		chunked bool
		code    string
	}{{"exact", int64(len(resultVideo)), resultVideo, "video/mp4", false, ""}, {"declared-over", int64(len(resultVideo) - 1), resultVideo, "video/mp4", false, "result_size_limit"}, {"stream-over", int64(len(resultVideo) - 1), resultVideo, "video/mp4", true, "result_size_limit"}, {"wrong-mime", 1 << 20, resultVideo, "text/html", false, "unsupported_result_media"}, {"wrong-magic", 1 << 20, []byte("not a video"), "video/mp4", false, "unsupported_result_media"}, {"empty", 1 << 20, nil, "video/mp4", false, "unsupported_result_media"}} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.mime)
				if tc.chunked {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				w.Write(tc.body)
			})
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, tc.max))
			if tc.code == "" {
				if e != nil || !r.Successful() {
					t.Fatal(e)
				}
			} else {
				assertDownloadFault(t, e, tc.code)
				if r.Successful() {
					t.Fatal("invalid transfer verified")
				}
			}
			if int64(b.Len()) > tc.max {
				t.Fatal("writer exceeded size bound")
			}
		})
	}
	tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Write(resultVideo)
	})
	var b bytes.Buffer
	writer := writerFunc(func(p []byte) (int, error) { b.Write(p[:5]); return 5, errors.New("private-disk-path") })
	r, e := DownloadResult(context.Background(), "https://result.example/file", writer, downloadOptions(tr, 1<<20))
	assertDownloadFault(t, e, "result_write_unconfirmed")
	if r.facts.WrittenBytes != 5 || r.facts.WrittenSHA256 != hashBytes(b.Bytes()) || r.Successful() {
		t.Fatal("short write misreported")
	}
}
func TestResultSupportedCompressionHashesDecodedBytes(t *testing.T) {
	for _, encoding := range []string{"gzip", "deflate-zlib", "deflate-raw"} {
		t.Run(encoding, func(t *testing.T) {
			var packed bytes.Buffer
			var encoder io.WriteCloser
			switch encoding {
			case "gzip":
				encoder = gzip.NewWriter(&packed)
			case "deflate-zlib":
				encoder = zlib.NewWriter(&packed)
			default:
				encoder, _ = flate.NewWriter(&packed, flate.DefaultCompression)
			}
			encoder.Write(resultVideo)
			encoder.Close()
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				kind := encoding
				if strings.HasPrefix(kind, "deflate") {
					kind = "deflate"
				}
				w.Header().Set("Content-Encoding", kind)
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(packed.Bytes())
			})
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, 1<<20))
			if e != nil || !r.Successful() || r.facts.ReadSHA256 != hashBytes(resultVideo) || !bytes.Equal(b.Bytes(), resultVideo) {
				t.Fatalf("compressed transfer differs: %v", e)
			}
		})
	}
}
func TestResultRevokedBeforeNetworkAndConcurrentPrivateReceipts(t *testing.T) {
	tr := NewResultTransport()
	tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("revoked download resolved DNS")
		return nil, nil
	}
	options := downloadOptions(tr, 100)
	options.Authorize = func(context.Context) error { return errors.New("private") }
	var b bytes.Buffer
	_, e := DownloadResult(context.Background(), "https://result.example/file", &b, options)
	assertDownloadFault(t, e, "authorization_revoked")
	tr, _ = resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Write(resultVideo)
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/file", &out, downloadOptions(tr, 1<<20))
			if e != nil || !r.Successful() {
				t.Error("concurrent private transfer failed")
			}
		}()
	}
	wg.Wait()
}

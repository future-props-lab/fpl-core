package videoprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResultOriginalMediaAndPublicIPVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/result_source_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Python string
		Source map[string]string `json:"source_sha256"`
		IPs    []struct {
			Address           string
			Public, Synthetic bool
		} `json:"ip_vectors"`
		Media []struct {
			Head, MIME string
			Result     []string
		} `json:"media_vectors"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(fixture.Python, "3.13.") || len(fixture.IPs) != 147 || len(fixture.Media) != 380 {
		t.Fatal("missing source policy vectors")
	}
	for name, want := range fixture.Source {
		raw, e := os.ReadFile(filepath.Join("../../maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/generation", name))
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("source result contract changed; review and regenerate vectors")
		}
	}
	for _, v := range fixture.IPs {
		ip, e := netip.ParseAddr(v.Address)
		if e != nil {
			t.Fatal(e)
		}
		if publicResultIP(ip) != v.Public || syntheticResultIP(ip) != v.Synthetic {
			t.Errorf("source address policy differs for synthetic fixture %s", v.Address)
		}
	}
	for _, v := range fixture.Media {
		head, e := hex.DecodeString(v.Head)
		if e != nil {
			t.Fatal(e)
		}
		kind, mime, ext := generatedType(head, v.MIME)
		if v.Result == nil {
			if kind != "" || mime != "" || ext != "" {
				t.Fatal("accepted source-invalid magic/MIME")
			}
		} else if kind != v.Result[0] || mime != v.Result[1] || ext != v.Result[2] {
			t.Fatal("source media contract mismatch")
		}
	}
}
func TestResultDNSMixedPrivateSyntheticAndDoH(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		answers    []string
		doh        bool
		code       string
	}{{"mixed-private", "result.example", []string{"8.8.8.8", "10.0.0.1"}, false, "nonpublic_result_address"}, {"synthetic-mixed-private", "result.example", []string{"198.18.0.1", "10.0.0.1"}, false, "nonpublic_result_address"}, {"local-synthetic", "service.local", []string{"198.18.0.1"}, false, "nonpublic_result_address"}, {"single-label-synthetic", "service", []string{"198.18.0.1"}, false, "nonpublic_result_address"}, {"synthetic-valid", "result.example", []string{"198.18.0.1"}, true, ""}, {"synthetic-ipv6-valid", "result.example", []string{"2001:2::1"}, true, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			var dnsQueries, downloads, dials atomic.Int32
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Host == "1.1.1.1" {
					dnsQueries.Add(1)
					if r.URL.Path != "/dns-query" || r.URL.Query().Get("name") != "result.example" || r.Header.Get("Accept") != "application/dns-json" {
						t.Error("wrong fixed bootstrap DNS query")
					}
					if r.URL.Query().Get("type") == "A" {
						fmt.Fprint(w, `{"Status":0,"Answer":[{"type":1,"data":"8.8.8.8"}]}`)
					} else {
						fmt.Fprint(w, `{"Status":0,"Answer":[]}`)
					}
					return
				}
				downloads.Add(1)
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(resultVideo)
			})
			tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				ips := []netip.Addr{}
				for _, s := range tc.answers {
					ips = append(ips, netip.MustParseAddr(s))
				}
				return ips, nil
			}
			old := tr.dial
			tr.dial = func(ctx context.Context, n, a string) (net.Conn, error) { dials.Add(1); return old(ctx, n, a) }
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://"+tc.host+"/file", &b, downloadOptions(tr, 1<<20))
			if tc.code != "" {
				assertDownloadFault(t, e, tc.code)
				if dials.Load() != 0 {
					t.Fatal("private DNS allowed external request")
				}
			} else if e != nil || !r.Successful() || dnsQueries.Load() != 2 || downloads.Load() != 1 || dials.Load() != 3 {
				t.Fatalf("synthetic DNS fallback differs %v", e)
			}
		})
	}
}
func TestResultDoHRejectsPrivateRedirectOversizeAndRevocation(t *testing.T) {
	for _, name := range []string{"private-answer", "redirect", "too-big", "revoked"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var revoked atomic.Bool
			tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Host != "1.1.1.1" {
					t.Error("unverified origin request")
				}
				switch name {
				case "private-answer":
					fmt.Fprint(w, `{"Status":0,"Answer":[{"type":1,"data":"127.0.0.1"}]}`)
				case "redirect":
					w.Header().Set("Location", "https://result.example/private")
					w.WriteHeader(302)
				case "too-big":
					fmt.Fprint(w, `{"Status":0,"padding":"`+strings.Repeat("x", 64<<10)+`"}`)
				case "revoked":
					revoked.Store(true)
					fmt.Fprint(w, `{"Status":0,"Answer":[{"type":1,"data":"8.8.8.8"}]}`)
				}
			})
			tr.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("198.18.0.1")}, nil
			}
			options := downloadOptions(tr, 1<<20)
			options.Authorize = func(context.Context) error {
				if revoked.Load() {
					return fmt.Errorf("private-token")
				}
				return nil
			}
			var b bytes.Buffer
			r, e := DownloadResult(context.Background(), "https://result.example/file", &b, options)
			if e == nil || r.Successful() || calls.Load() != 1 || b.Len() != 0 {
				t.Fatal("unverified DNS response used")
			}
		})
	}
}
func TestResultIDNAIPv6AndTLSValidation(t *testing.T) {
	u, port, e := resultURL("https://[2606:4700:4700::1111]/file")
	if e != nil || u.Hostname() != "2606:4700:4700::1111" || port != "443" {
		t.Fatal("valid public IPv6 URL rejected")
	}
	var looked atomic.Bool
	tr, _ := resultFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "xn--fiqs8s.example" || r.TLS.ServerName != "xn--fiqs8s.example" {
			t.Error("IDNA Host/SNI differs")
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Write(resultVideo)
	})
	tr.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host != "xn--fiqs8s.example" {
			t.Error("resolver received unnormalized IDNA")
		}
		looked.Store(true)
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	var b bytes.Buffer
	r, e := DownloadResult(context.Background(), "https://中国.example/file", &b, downloadOptions(tr, 1<<20))
	if e != nil || !r.Successful() || !looked.Load() {
		t.Fatalf("IDNA source compatibility %v", e)
	}
	tr, _ = resultFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("TLS-invalid origin received HTTP") })
	tr.roots = nil
	b.Reset()
	r, e = DownloadResult(context.Background(), "https://result.example/file", &b, downloadOptions(tr, 1<<20))
	if e == nil || r.Successful() || b.Len() != 0 {
		t.Fatal("TLS verification disabled")
	}
}

package mediarender

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestVideoInfoMatchesSourceContainerAndAlphaRules(t *testing.T) {
	cases := []struct{ raw, header, container, codec, alpha string }{
		{`{"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","tags":{"major_brand":"isom"}},"streams":[{"codec_type":"audio","codec_name":"aac"},{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p"}]}`, "", "MP4", "h264", "absent"},
		{`{"format":{"format_name":"mov","tags":{"major_brand":"qt  "}},"streams":[{"codec_type":"video","codec_name":"prores","pix_fmt":"yuva444p12le"}]}`, "", "MOV", "prores", "present"},
		{`{"format":{"format_name":"matroska,webm"},"streams":[{"codec_type":"video","codec_name":"vp9","pix_fmt":"yuv420p","tags":{"ALPHA_MODE":"1"}}]}`, "\x1a\x45\xdf\xa3\x42\x82\x84webm", "WebM", "vp9", "present"},
		{`{"format":{"format_name":"matroska,webm"},"streams":[]}`, "\x42\x82\x88matroska", "Matroska", "", "unknown"},
		{`{"format":{"format_name":"matroska,webm"}}`, "\x42\x82\xff", "Matroska / WebM", "", "unknown"},
	}
	for _, c := range cases {
		out, err := decodeVideoInfo([]byte(c.raw), []byte(c.header))
		if err != nil || out.Container == nil || *out.Container != c.container || out.AlphaChannel != c.alpha {
			t.Fatalf("%+v %v", out, err)
		}
		if c.codec != "" && (out.Codec == nil || *out.Codec != c.codec) {
			t.Fatal("wrong first video stream", out)
		}
	}
	if _, err := decodeVideoInfo([]byte("invalid"), nil); err == nil {
		t.Fatal("invalid probe JSON accepted")
	}
}

type inspectorHook struct {
	after    func()
	wrongSHA bool
}

func (inspectorHook) Thumbnail(context.Context, io.ReaderAt, int64, int) (Image, error) {
	panic("inspection must not render")
}
func (e inspectorHook) InspectVideo(ctx context.Context, r io.ReaderAt, size int64) (VideoInfo, string, error) {
	raw, err := io.ReadAll(io.NewSectionReader(r, 0, size))
	sha := sha256.Sum256(raw)
	sum := hex.EncodeToString(sha[:])
	if e.wrongSHA {
		sum = strings.Repeat("0", 64)
	}
	if e.after != nil {
		e.after()
	}
	return VideoInfo{AlphaChannel: "unknown"}, sum, err
}
func TestVideoInfoRevalidatesAuthorityFullBytesAndBorrowedOffset(t *testing.T) {
	s := source(t, []byte("borrowed-video-original"))
	s.Kind = "video"
	s.MIME = "video/mp4"
	s.File.Seek(3, io.SeekStart)
	if _, err := NewWithVideo(nil, inspectorHook{}).VideoInfo(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	offset, _ := s.File.Seek(0, io.SeekCurrent)
	if offset != 3 {
		t.Fatal("changed original offset")
	}
	revoked := false
	denied := errors.New("revoked during inspection")
	s.Revalidate = func(context.Context) error {
		if revoked {
			return denied
		}
		return nil
	}
	if _, err := NewWithVideo(nil, inspectorHook{after: func() { revoked = true }}).VideoInfo(context.Background(), s); !errors.Is(err, denied) {
		t.Fatal("revoked result escaped", err)
	}
	s.Revalidate = func(context.Context) error { return nil }
	if _, err := NewWithVideo(nil, inspectorHook{wrongSHA: true}).VideoInfo(context.Background(), s); err == nil {
		t.Fatal("wrong staged SHA accepted")
	}
	if _, err := NewWithVideo(nil, inspectorHook{after: func() { os.WriteFile(s.File.Name(), []byte("different"), 0600) }}).VideoInfo(context.Background(), s); err == nil {
		t.Fatal("changed original accepted")
	}
}
func TestActualVideoInfoUsesDeployedProbeAndPreservesSource(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, _ := videoVectors(t)
	for _, input := range inputs {
		t.Run(input.Case, func(t *testing.T) {
			s := source(t, input.Original)
			s.Kind = "video"
			s.MIME = videoMIME(input.Extension)
			info, err := NewWithVideo(nil, engine).VideoInfo(context.Background(), s)
			if err != nil || info.Container == nil || info.Codec == nil || info.PixelFormat == nil {
				t.Fatalf("%+v %v", info, err)
			}
			want := map[string]string{"mp4": "MP4", "mov": "MOV", "webm": "WebM", "mkv": "Matroska"}[input.Extension]
			if *info.Container != want {
				t.Fatal("container", *info.Container, want)
			}
			if strings.Contains(input.Case, "alpha") && info.AlphaChannel != "present" {
				t.Fatal("lost declared alpha", info)
			}
			sum, err := digest(context.Background(), s.File, s.ByteSize)
			if err != nil || sum != input.SHA256 {
				t.Fatal("original modified", err)
			}
		})
	}
}

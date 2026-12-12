package mediarender

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestEnvironmentNeverDiscoversToolsOrBypassesAuthority(t *testing.T) {
	for _, path := range []string{"", "relative"} {
		get := func(string) string { return path }
		if _, err := RequireEnvironment(get); err == nil {
			t.Fatal("required preview configuration accepted", path)
		}
		r := FromEnvironment(get)
		if r.video.(VideoEngine).FFmpeg != "" {
			t.Fatal("derived command from a non-absolute directory")
		}
		s := source(t, []byte("not an engine input"))
		ctx := context.Background()
		v := Variant{Size: 128, Page: 1}
		checkUnavailable(t, r, s)
		denied := errors.New("no access")
		s.Revalidate = func(context.Context) error { return denied }
		if _, err := r.Thumbnail(ctx, s, v); !errors.Is(err, denied) {
			t.Fatalf("access must be checked first: %v", err)
		}
		s.Kind, s.MIME = "video", "video/mp4"
		s.Revalidate = func(context.Context) error { return nil }
		checkUnavailable(t, r, s)
		_, err := r.VideoInfo(ctx, s)
		code(t, err, "media_info_unavailable")
	}
}

func checkUnavailable(t *testing.T, r *Renderer, s Source) {
	t.Helper()
	_, err := r.Thumbnail(context.Background(), s, Variant{Size: 128, Page: 1})
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "media_engine_unavailable" {
		t.Fatalf("expected unavailable preview, got %v", err)
	}
}

func TestEnvironmentImageWithoutVideoTools(t *testing.T) {
	env := map[string]string{
		"FPL_MEDIA_ENGINE_PYTHON": os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"),
		"FPL_MEDIA_ENGINE_SCRIPT": os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT"),
	}
	if env["FPL_MEDIA_ENGINE_PYTHON"] == "" || env["FPL_MEDIA_ENGINE_SCRIPT"] == "" {
		t.Skip("explicit isolated Pillow interpreter and shared media script required")
	}
	get := func(k string) string { return env[k] }
	if _, err := RequireEnvironment(get); err == nil {
		t.Fatal("strict host missing video tools")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	r := FromEnvironment(get)
	s := source(t, buf.Bytes())
	result, err := r.Thumbnail(context.Background(), s, Variant{Size: 128, Page: 1})
	if err != nil || result.MIME != "image/webp" || result.Width != 4 || result.Height != 3 {
		t.Fatalf("image-only installation: %dx%d %v", result.Width, result.Height, err)
	}
	s.Kind, s.MIME = "video", "video/mp4"
	checkUnavailable(t, r, s)
}

func TestEnvironmentOnlyProbeCanInspectButCannotRender(t *testing.T) {
	ffmpeg := os.Getenv("FPL_TEST_MEDIA_FFMPEG")
	if ffmpeg == "" {
		t.Skip("explicit isolated video tools required")
	}
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(filepath.Dir(ffmpeg), "ffprobe"), filepath.Join(dir, "ffprobe")); err != nil {
		t.Fatal(err)
	}
	r := FromEnvironment(func(k string) string {
		if k == "FPL_MEDIA_ENGINE_TOOL_DIRECTORY" {
			return dir
		}
		return ""
	})
	inputs, _ := videoVectors(t)
	s := source(t, inputs[0].Original)
	s.Kind, s.MIME = "video", videoMIME(inputs[0].Extension)
	checkUnavailable(t, r, s)
	if info, err := r.VideoInfo(context.Background(), s); err != nil || info.Container == nil {
		t.Fatalf("probe-only installation: %+v %v", info, err)
	}
}

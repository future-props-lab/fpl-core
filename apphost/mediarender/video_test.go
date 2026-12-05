package mediarender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

type videoInputVector struct {
	Case, Extension string
	Original        []byte
	SHA256          string
}
type videoOutputVector struct {
	Case                string
	Size, Width, Height int
	SHA256              string
	Pixel               [4]int
	Positions           []string
}

func videoVectors(t *testing.T) ([]videoInputVector, []videoOutputVector) {
	t.Helper()
	var inputs struct{ Inputs []videoInputVector }
	var outputs struct{ Vectors []videoOutputVector }
	for _, entry := range []struct {
		path  string
		value any
	}{{"testdata/video-sources.json", &inputs}, {"testdata/video.json", &outputs}} {
		raw, err := os.ReadFile(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, entry.value); err != nil {
			t.Fatal(err)
		}
	}
	return inputs.Inputs, outputs.Vectors
}
func actualVideoEngine(t *testing.T) VideoEngine {
	t.Helper()
	python, script, ffmpeg := os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"), os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT"), os.Getenv("FPL_TEST_MEDIA_FFMPEG")
	if python == "" || script == "" || ffmpeg == "" {
		t.Skip("explicit independent media environment and absolute FFmpeg required")
	}
	return VideoEngine{FFmpeg: ffmpeg, Encoder: PythonEngine{Python: python, Script: script}}
}
func videoMIME(extension string) string {
	return map[string]string{"mp4": "video/mp4", "mov": "video/quicktime", "webm": "video/webm", "mkv": "video/x-matroska"}[extension]
}
func TestActualVideoThumbnailMatchesSourceSeekFallbackScaleAndWebPBytes(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, expected := videoVectors(t)
	for _, input := range inputs {
		for _, want := range expected {
			if want.Case != input.Case {
				continue
			}
			t.Run(fmt.Sprintf("%s-%d", want.Case, want.Size), func(t *testing.T) {
				s := source(t, input.Original)
				s.Kind = "video"
				s.MIME = videoMIME(input.Extension)
				if _, err := s.File.Seek(3, io.SeekStart); err != nil {
					t.Fatal(err)
				}
				positions := []string{}
				e := engine
				e.runTool = func(ctx context.Context, path string, args []string) ([]byte, bool, error) {
					for i, v := range args {
						if v == "-ss" {
							positions = append(positions, args[i+1])
							break
						}
					}
					return runVideoTool(ctx, path, args)
				}
				renderer := NewWithVideo(nil, e)
				result, err := renderer.Thumbnail(context.Background(), s, Variant{Size: want.Size, Page: 1})
				if err != nil {
					t.Fatal(err)
				}
				if fmt.Sprintf("%x", sha256.Sum256(result.Content)) != want.SHA256 || result.Width != want.Width || result.Height != want.Height || result.OriginalSHA256 != input.SHA256 {
					t.Fatal("actual Source video output mismatch", result.Width, result.Height, positions)
				}
				checkVideoPixel(t, engine.Encoder.Python, result.Content, want.Pixel)
				if strings.Join(positions, ",") != strings.Join(want.Positions, ",") {
					t.Fatal("Source seek/fallback changed", positions, want.Positions)
				}
				if offset, err := s.File.Seek(0, io.SeekCurrent); err != nil || offset != 3 {
					t.Fatal("borrowed video offset changed", offset, err)
				}
				checks := 0
				s.Revalidate = func(context.Context) error { checks++; return nil }
				positions = nil
				if _, err := renderer.Thumbnail(context.Background(), s, Variant{Size: want.Size, Page: 1}); err != nil || checks < 2 || len(positions) != 0 {
					t.Fatal("cache reused authority or reran FFmpeg", err, checks, positions)
				}
			})
		}
	}
}
func TestVideoThumbnailMIMEAliasesAndImagesOnlyConstructorDoNotBorrowTools(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, _ := videoVectors(t)
	var mkv []byte
	for _, v := range inputs {
		if v.Case == "mkv-short" {
			mkv = v.Original
		}
	}
	for _, mime := range []string{"video/x-matroska", "video/matroska", "application/x-matroska", "application/octet-stream"} {
		s := source(t, mkv)
		s.Kind = "video"
		s.MIME = mime
		if _, err := NewWithVideo(nil, engine).Thumbnail(context.Background(), s, Variant{128, 1}); err != nil {
			t.Fatal(mime, err)
		}
	}
	s := source(t, mkv)
	s.Kind = "video"
	s.MIME = "video/x-matroska"
	_, err := New(nil).Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "media_engine_unavailable")
	s.Kind = "image"
	s.MIME = "application/octet-stream"
	_, err = NewWithVideo(nil, engine).Thumbnail(context.Background(), s, Variant{128, 1})
	code(t, err, "thumbnail_unsupported")
	for _, kind := range []string{"audio", "document"} {
		s.Kind = kind
		s.MIME = "application/pdf"
		_, err = NewWithVideo(nil, engine).Thumbnail(context.Background(), s, Variant{128, 1})
		code(t, err, "thumbnail_unsupported")
	}
}
func TestVideoUnavailableAndInvalidContentDoNotFakeImage(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, _ := videoVectors(t)
	for _, path := range []string{"ffmpeg", "/does-not-exist/fpl-ffmpeg"} {
		bad := engine
		bad.FFmpeg = path
		_, err := bad.Thumbnail(context.Background(), bytes.NewReader(inputs[0].Original), int64(len(inputs[0].Original)), 128)
		code(t, err, "media_engine_unavailable")
	}
	_, err := engine.Thumbnail(context.Background(), bytes.NewReader([]byte("not a video")), 11, 128)
	code(t, err, "preview_failed")
	validHeader := []byte("....ftypisom....not a movie")
	_, err = engine.Thumbnail(context.Background(), bytes.NewReader(validHeader), int64(len(validHeader)), 128)
	code(t, err, "preview_failed")
}
func TestVideoCleanupUnknownRetainsPrivateStageAndNeverFallsBack(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, _ := videoVectors(t)
	directory := t.TempDir()
	t.Setenv("TMPDIR", directory)
	calls := 0
	engine.runTool = func(context.Context, string, []string) ([]byte, bool, error) {
		calls++
		return nil, false, errors.Join(videoUnavailable(), process.ErrDuplexCleanup)
	}
	_, err := engine.Thumbnail(context.Background(), bytes.NewReader(inputs[0].Original), int64(len(inputs[0].Original)), 128)
	if err == nil || !errors.Is(err, process.ErrDuplexCleanup) || calls != 1 {
		t.Fatal("unknown cleanup triggered fallback", err, calls)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatal("unconfirmed private copy removed", entries, err)
	}
	stage := filepath.Join(directory, entries[0].Name())
	info, err := os.Stat(stage)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("private stage permissions", err)
	}
	original, err := os.ReadFile(filepath.Join(stage, "original"))
	if err != nil || !bytes.Equal(original, inputs[0].Original) {
		t.Fatal("unconfirmed original copy lost", err)
	}
}
func TestVideoToolBoundedOutputAndCancellationConfirmCleanup(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"overflow", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			start := time.Now()
			_, confirmed, err := runVideoTool(ctx, executable, []string{"-test.run=^TestVideoToolHelper$", "--", mode})
			if err == nil || !confirmed || time.Since(start) > 6*time.Second {
				t.Fatal("bounded tool cleanup failed", confirmed, err, time.Since(start))
			}
		})
	}
}
func TestVideoToolHelper(t *testing.T) {
	marker := -1
	for i, arg := range os.Args {
		if arg == "--" {
			marker = i
			break
		}
	}
	if marker < 0 || marker+1 >= len(os.Args) {
		return
	}
	switch os.Args[marker+1] {
	case "overflow":
		os.Stdout.Write(bytes.Repeat([]byte("x"), MaxOutputBytes+1024))
		time.Sleep(time.Minute)
	case "cancel":
		fmt.Print("started")
		time.Sleep(time.Minute)
	}
}

func checkVideoPixel(t *testing.T, python string, data []byte, want [4]int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "actual.webp")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	run, err := process.Run(context.Background(), process.Options{Executable: python, Args: []string{"-I", "-B", "-c", `from PIL import Image
import json,sys
with Image.open(sys.argv[1]) as image:
 print(json.dumps(image.convert("RGBA").getpixel((image.width//2,image.height//2))))`, file}, MaxStdout: 256, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal("actual video WebP decode", err)
	}
	var got [4]int
	if json.Unmarshal(run.Output, &got) != nil || got != want {
		t.Fatal("Source video pixel mismatch", got, want)
	}
}

func TestVideoConfirmedPNGEncodingFailureFallsBackButDeploymentFailureDoesNot(t *testing.T) {
	engine := actualVideoEngine(t)
	inputs, _ := videoVectors(t)
	for _, unavailable := range []bool{false, true} {
		e := engine
		calls := 0
		if unavailable {
			e.Encoder.Python = "/missing/python"
		}
		e.runTool = func(ctx context.Context, tool string, args []string) ([]byte, bool, error) {
			calls++
			if calls == 1 {
				return []byte("bad PNG"), true, nil
			}
			return runVideoTool(ctx, tool, args)
		}
		_, err := e.Thumbnail(context.Background(), bytes.NewReader(inputs[0].Original), int64(len(inputs[0].Original)), 128)
		if unavailable {
			code(t, err, "media_engine_unavailable")
			if calls != 1 {
				t.Fatal("retried missing encoder")
			}
		} else if err != nil || calls != 2 {
			t.Fatal("confirmed failed PNG did not follow Source fallback", err, calls)
		}
	}
}

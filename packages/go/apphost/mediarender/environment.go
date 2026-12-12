package mediarender

import (
	"errors"
	"os"
	"path/filepath"
)

// FromEnvironment equips an optional file browser. The engines check each
// capability on demand: image encoding, video covers and ffprobe inspection
// can fail independently without preventing the host from opening its stores.
func FromEnvironment(getenv func(string) string) *Renderer {
	video := environmentEngine(getenv)
	return NewWithVideo(video.Encoder, video)
}

func environmentEngine(getenv func(string) string) VideoEngine {
	video := VideoEngine{Encoder: PythonEngine{
		Python: getenv("FPL_MEDIA_ENGINE_PYTHON"),
		Script: getenv("FPL_MEDIA_ENGINE_SCRIPT"),
	}}
	// Never turn a missing directory into a bare executable name.
	if tools := getenv("FPL_MEDIA_ENGINE_TOOL_DIRECTORY"); filepath.IsAbs(tools) {
		video.FFmpeg = filepath.Join(tools, "ffmpeg")
	}
	return video
}

// RequireEnvironment checks the full installation before the host opens its
// stores. It does not run the supplied programs or expose their paths in errors.
func RequireEnvironment(getenv func(string) string) (*Renderer, error) {
	video := environmentEngine(getenv)
	for _, item := range []struct {
		path       string
		executable bool
	}{
		{video.Encoder.Python, true},
		{video.Encoder.Script, false},
		{video.FFmpeg, true},
		{filepath.Join(filepath.Dir(video.FFmpeg), "ffprobe"), true},
	} {
		if !filepath.IsAbs(item.path) {
			return nil, errors.New("图片与视频预览配置缺失；请通过应用正常启动入口加载已安装引擎")
		}
		info, err := os.Stat(item.path)
		if err != nil || !info.Mode().IsRegular() || item.executable && info.Mode().Perm()&0111 == 0 {
			return nil, errors.New("图片与视频预览引擎不可用；请检查已安装的引擎配置")
		}
	}
	return NewWithVideo(video.Encoder, video), nil
}

package assetapi

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"os"
	"testing"
)

func TestMediaInfoUsesOriginalOwnerAndLiveApplicationAuthority(t *testing.T) {
	ffmpeg := os.Getenv("FPL_TEST_MEDIA_FFMPEG")
	if ffmpeg == "" {
		t.Skip("explicit deployment ffmpeg required")
	}
	var vectors struct {
		Inputs []struct {
			Original  []byte
			Extension string
		}
	}
	raw, err := os.ReadFile("../mediarender/testdata/video-sources.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	input := vectors.Inputs[0]
	h := thumbnailFixture(t, mediarender.NewWithVideo(nil, mediarender.VideoEngine{FFmpeg: ffmpeg}))
	file := uploadThumbnail(t, h, "info-own", input.Original, "video/mp4", "video.mp4", "owner")
	w := h.call("GET", "/v1/files/"+file.ID+"/media-info", "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var info mediarender.VideoInfo
	if json.Unmarshal(w.Body.Bytes(), &info) != nil || info.Container == nil || info.Codec == nil {
		t.Fatal(w.Body.String())
	}
	foreign := uploadThumbnail(t, h, "info-foreign", input.Original, "video/mp4", "video.mp4", "foreign")
	if w = h.call("GET", "/v1/files/"+foreign.ID+"/media-info", ""); w.Code != 404 {
		t.Fatal("foreign original exposed", w.Code)
	}
	h.authority.revoked = true
	if w = h.call("GET", "/v1/files/"+file.ID+"/media-info", ""); w.Code != 401 {
		t.Fatal("revoked request accepted", w.Code)
	}
}

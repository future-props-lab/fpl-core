package videoprovider

import "testing"

func TestDefaultSeedRangesSourceIntervals(t *testing.T) {
	for _, tc := range []struct {
		kind, model string
		min, max    uint64
		required    bool
	}{
		{AutoDL, "minimax_h3_adl_int8", 0, 999999999999999, true},
		{AutoDL, "minimax_h3_zm_titi", 0, 0, false},
		{AutoDL, "minimax_h3_zm_titim", 0, 0, false},
		{AutoDL, "minimax_h3_zm_nono", 0, 0, false},
		{AutoDL, "minimax_h3_zm_u30", 0, 999999999999999, true},
		{AutoDL, "minimax_h3_zm_u24", 0, 999999999999999, true},
		{AutoDL, "minimax_h3_zm_u08", 0, 999999999999999, true},
		{AutoDL, "minimax_h3_image_audio_to_video_v2_15s", 1, 999999999999999, true},
		{AutoDL, "minimax_h3_lightx2v_v5_15s", 1, 999999999999999, true},
		{AutoDL, "minimax_h3_image_audio_to_video_v2", 1, 999999999999999, true},
		{AutoDL, "minimax_h3_image_audio_to_video", 0, 0, false},
		{AutoDL, "minimax_h3_lightx2v_v5", 1, 999999999999999, true},
		{AutoDL, "minimax_h3_lightx2v_no_pic", 1, 999999999999999, true},
		{AutoDL, "minimax_h3_lightx2v", 1, 999999999999999, true},
		{AutoDL, motion, 1, 999999999999999, true},
		{Zealman, U17, 0, 0, false},
		{Zealman, U06, 0, 1 << 50, true},
	} {
		min, max, required, err := DefaultSeedRange(tc.kind, tc.model)
		if err != nil || min != tc.min || max != tc.max || required != tc.required {
			t.Errorf("source seed range differs for %s", tc.model)
		}
	}
	for _, pair := range [][2]string{{"autodl", "minimax_h3_adl_int8"}, {AutoDL, "unknown"}, {Zealman, "unknown"}} {
		if _, _, _, err := DefaultSeedRange(pair[0], pair[1]); err == nil {
			t.Fatal("unknown workflow gained random default")
		}
	}
}

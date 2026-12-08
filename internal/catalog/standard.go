package catalog

// StandardKind describes wire compatibility, not a supplier or model brand.
// Historical kinds remain decodable, but never acquire new execution power.
func StandardKind(kind string) bool {
	return kind == "openai" || kind == "openai_responses" || kind == "deepseek"
}

func ActiveKind(kind string) bool { return StandardKind(kind) || kind == "a2a" }

func RetiredKind(kind string) bool {
	switch kind {
	case "anthropic", "volcengine_image", "volcengine_video", "zealman_video", "autodl_video", "local_qwen_tts", "local_zonos_tts", "local_relayvsr", "local_ffmpeg", "local", "local_management":
		return true
	}
	return false
}

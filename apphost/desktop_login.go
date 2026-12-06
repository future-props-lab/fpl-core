package apphost

import (
	_ "embed"
	"html/template"
	"strings"
)

//go:embed desktop_login.html
var desktopDocument string
var desktopPage = template.Must(template.New("desktop-login").Parse(desktopDocument))

func desktopVisuals(application string) map[string]string {
	kind := strings.TrimPrefix(application, "dsh-")
	tagline, description := "让灵感，继续发生。", "回到熟悉的创作，继续下一段故事。"
	switch kind {
	case "visual-workshop":
		tagline, description = "让灵感，连成世界。", "角色、场景与故事，从这里继续。"
	case "video-editor":
		tagline, description = "把片刻，剪成故事。", "镜头、节奏与声音，从这里继续。"
	case "presentation-workshop":
		tagline, description = "让想法，自在呈现。", "从一个想法，到一场精彩表达。"
	case "thought-workshop":
		tagline, description = "让思绪，慢慢成形。", "收集灵感，连接知识，留下思考。"
	case "galgame-workshop":
		tagline, description = "让故事，拥有可能。", "角色、对白与分支，等待下一次相遇。"
	case "audio-annotation":
		tagline, description = "让每一声，都清晰。", "听见细节，记录值得留下的声音。"
	default:
		kind = ""
	}
	icon := ""
	if kind != "" {
		icon = "/brand/" + kind + "-mark.png"
	}
	lead, tail, _ := strings.Cut(tagline, "，")
	return map[string]string{"Kind": kind, "Tagline": tagline, "TaglineLead": lead + "，", "TaglineTail": tail, "Description": description, "IconURL": icon}
}

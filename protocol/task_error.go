package protocol

import (
	"regexp"
	"strings"
	"unicode"
)

var publicURLs = regexp.MustCompile(`https?://[^\s<>"']+`)
var publicSecrets = regexp.MustCompile(`(?i)(bearer\s+[^\s,;"']+|sk-[a-z0-9_-]+|(?:api[_ -]?key|access[_ -]?token|authorization|password|secret)["']?\s*[:=]\s*["']?[^\s,;"']+)`)
var publicErrorCode = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,96}$`)
var privatePaths = regexp.MustCompile(`(?:/Users/|/home/|/private/|[A-Za-z]:\\)[^\s<>"']+`)

// PublicModelReason is only for explicit provider error-message fields, not
// raw SDK/HTTP errors (which may embed credentials, headers or request bodies).
func PublicModelReason(message string) string {
	message = publicURLs.ReplaceAllString(message, "[服务地址已隐藏]")
	message = publicSecrets.ReplaceAllString(message, "[密钥已隐藏]")
	message = privatePaths.ReplaceAllString(message, "[本机路径已隐藏]")
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message)
	runes := []rune(strings.TrimSpace(message))
	if len(runes) > 600 {
		return string(runes[:600]) + "…"
	}
	return string(runes)
}

// PublicMessage trusts only Core's explicitly public standard-model errors.
// Unknown historical/custom driver messages remain private; show their code.
func (e *TaskError) PublicMessage() string {
	if e == nil {
		return "生成失败，模型服务未提供具体原因"
	}
	switch e.Code {
	case "model_input_rejected", "upstream_rejected", "upstream_result_unknown", "video_generation_failed", "video_generation_cancelled":
		if text := PublicModelReason(e.Message); text != "" {
			return text
		}
	}
	if reason := ModelFailureReason(e.Code); reason != "" {
		return reason
	}
	code := e.Code
	if !publicErrorCode.MatchString(code) {
		code = "unknown_error"
	}
	return "模型执行失败（错误码：" + code + "），请检查模型服务的任务记录"
}

func ModelFailureReason(code string) string {
	return map[string]string{
		"invalid_input":                "输入素材或参数不符合模型接口要求，请检查文件格式和参数范围",
		"input_too_large":              "输入素材超过模型接口大小限制，请压缩文件或减少参考数量",
		"input_unavailable":            "输入素材读取失败，请确认素材仍可用",
		"invalid_reference_layout":     "参考素材与当前请求不匹配，请重新核对参考列表",
		"unsupported_reference_layout": "当前接口不支持此参考素材组合，请调整参考数量或模型",
		"reserved_parameter":           "请求包含保留参数，请检查模型参数配置",
		"conflicting_parameter":        "同一模型参数被重复设置且存在冲突，请检查参数配置",
		"credential_unreadable":        "无法读取模型连接的API密钥，请重新配置接入",
		"video_id_unconfirmed":         "模型服务未返回有效任务编号，请核对原任务，避免重复提交",
		"video_query_unconfirmed":      "查询模型任务失败，请保留原任务编号并稍后核对",
		"video_content_unconfirmed":    "模型已返回任务，但生成文件仍无法确认，请核对原任务",
		"video_result_unconfirmed":     "模型任务结果无法确认，请核对原任务状态",
		"unknown_video_status":         "模型返回了无法识别的任务状态，请核对原任务",
		"invalid_result":               "模型响应不符合接口约定，无法确认生成结果",
		"execution_interrupted":        "执行被中断，结果尚未确认，请核对原任务，避免重复提交",
		"upstream_rejected":            "模型服务拒绝了请求，请检查参数、账号权限和额度",
		"upstream_result_unknown":      "模型服务连接异常，结果尚未确认，请核对原任务，避免重复提交",
	}[code]
}

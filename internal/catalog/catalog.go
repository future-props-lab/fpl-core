package catalog

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Category struct {
	ID      string  `json:"id"`
	Label   string  `json:"label"`
	Type    string  `json:"type"`
	SubType *string `json:"sub_type"`
}

var categories = []Category{{ID: "text_generation", Label: "文本生成", Type: "text"}, {ID: "other_general", Label: "通用能力", Type: "text"}, {ID: "image_generation", Label: "图像生成", Type: "image"}, {ID: "video_generation", Label: "视频生成", Type: "video"}, {ID: "video_enhancement", Label: "视频增强", Type: "video"}, {ID: "speech_synthesis", Label: "语音合成", Type: "audio"}, {ID: "speech_recognition", Label: "语音识别", Type: "audio"}, {ID: "music_generation", Label: "音乐生成", Type: "audio"}}
var capabilities = map[string][]string{"openai": {"chat", "vision", "tools", "speech_recognition", "speech_synthesis", "image_generation", "video_generation", "audio_generation"}, "openai_responses": {"chat", "vision", "tools", "speech_recognition", "speech_synthesis", "image_generation", "video_generation", "audio_generation"}, "a2a": {"chat", "vision", "tools"}, "deepseek": {"chat", "tools"}, "anthropic": {"chat", "vision", "tools"}, "volcengine_image": {"image_generation"}, "volcengine_video": {"video_generation"}, "zealman_video": {"video_generation"}, "autodl_video": {"video_generation"}, "local_qwen_tts": {"speech_synthesis"}, "local_zonos_tts": {"speech_synthesis"}, "local_relayvsr": {"video_enhancement"}, "local_ffmpeg": {"video_enhancement"}}

func Categories() []Category { return append([]Category(nil), categories...) }
func ProviderCapabilities() map[string][]string {
	out := map[string][]string{}
	for k, v := range capabilities {
		if RetiredKind(k) {
			continue
		}
		out[k] = append([]string(nil), v...)
	}
	return out
}

type Catalog struct {
	Store  *taskstore.Store
	Cipher *secrets.Cipher
	Native func(context.Context) ([]Provider, error)
}

func (c Catalog) Saved(ctx context.Context) (Document, int64, error) {
	cfg, err := c.Store.Config(ctx, "catalog", json.RawMessage(`{"providers":[],"suppliers":[],"default_model_ids":{}}`))
	if err != nil {
		return Document{}, 0, err
	}
	var d Document
	if err := json.Unmarshal(cfg.Value, &d); err != nil {
		return d, 0, err
	}
	if d.Providers == nil {
		d.Providers = []Provider{}
	}
	if d.Suppliers == nil {
		d.Suppliers = []Supplier{}
	}
	if d.Defaults == nil {
		d.Defaults = map[string]string{}
	}
	return d, cfg.Revision, nil
}
func (c Catalog) Secret(ctx context.Context, reference string) (string, error) {
	cfg, err := c.Store.Config(ctx, "credential:"+reference, json.RawMessage(`""`))
	if err != nil {
		return "", err
	}
	var encoded string
	if err := json.Unmarshal(cfg.Value, &encoded); err != nil {
		return "", err
	}
	if encoded == "" {
		return "", nil
	}
	return c.Cipher.Decrypt(encoded)
}
func credentialReference(id string) string { return "PROVIDER_" + strings.ReplaceAll(id, "-", "_") }
func (c Catalog) View(ctx context.Context) (View, error) {
	d, revision, err := c.Saved(ctx)
	if err != nil {
		return View{}, err
	}
	view := View{Revision: revision, Providers: []ProviderView{}, Suppliers: []SupplierView{}, Defaults: d.Defaults}
	for purpose, id := range view.Defaults {
		if purpose == "voice" {
			delete(view.Defaults, purpose)
			continue
		}
		for _, p := range d.Providers {
			if RetiredKind(p.Kind) {
				for _, m := range p.Models {
					if m.ID == id {
						delete(view.Defaults, purpose)
					}
				}
			}
		}
	}
	for _, p := range d.Providers {
		secret, err := c.Secret(ctx, credentialReference(p.ID))
		if err != nil {
			return view, err
		}
		if RetiredKind(p.Kind) {
			p.Enabled = false
			for i := range p.Models {
				p.Models[i].Enabled = false
				p.Models[i].Availability = "retired"
			}
		}
		view.Providers = append(view.Providers, publicProvider(p, secret != ""))
	}
	if c.Native != nil {
		native, err := c.Native(ctx)
		if err != nil {
			return view, err
		}
		for _, p := range native {
			view.Providers = append(view.Providers, publicProvider(p, false))
		}
	}
	for _, s := range d.Suppliers {
		if s.ManagedFields == nil {
			s.ManagedFields = []string{}
		}
		view.Suppliers = append(view.Suppliers, SupplierView(s))
	}
	return view, nil
}

func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", fault.New(422, "validation", "供应商地址必须是无凭证的 HTTP(S) URL")
	}
	loopback := strings.EqualFold(u.Hostname(), "localhost")
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		loopback = ip.IsLoopback()
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", fault.New(422, "validation", "远程供应商地址必须使用 HTTPS；HTTP 仅允许本机回环地址")
	}
	return raw, nil
}

type connectionModel struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Icon         string   `json:"icon"`
	Capabilities []string `json:"capabilities"`
	Enabled      bool     `json:"enabled"`
}
type Connection struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Kind          string            `json:"kind"`
	BaseURL       string            `json:"base_url"`
	Icon          string            `json:"icon"`
	CredentialRef string            `json:"credential_ref"`
	Enabled       bool              `json:"enabled"`
	Models        []connectionModel `json:"models"`
}
type Selection struct {
	Kind         string `json:"kind"`
	ConnectionID string `json:"connection_id"`
	Model        string `json:"model"`
}

func (c Catalog) Save(ctx context.Context, d Document, expected int64, secretReference string, secret *string) (View, error) {
	if err := c.ArchiveStandardRetirement(ctx); err != nil {
		return View{}, err
	}
	connections := []Connection{}
	providerIDs := map[string]bool{}
	validID := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,79}$`)
	suppliers := map[string]bool{}
	for _, s := range d.Suppliers {
		suppliers[s.ID] = true
	}
	for index := range d.Providers {
		p := &d.Providers[index]
		if RetiredKind(p.Kind) {
			p.Enabled = false
			for i := range p.Models {
				p.Models[i].Enabled = false
				p.Models[i].Availability = "retired"
			}
		}
		if (!validID.MatchString(p.ID) && !canonicalLegacyProviderID(p.ID)) || providerIDs[p.ID] || len(p.Models) > 500 || len(p.BaseURL) > 1024 {
			return View{}, fault.New(422, "validation", "连接标识重复、无效或模型数量超限")
		}
		providerIDs[p.ID] = true
		allowed, ok := capabilities[p.Kind]
		if !ok || strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 120 {
			return View{}, fault.New(422, "validation", "连接名称或协议类型无效")
		}
		if p.SupplierID != nil && *p.SupplierID != "" && !suppliers[*p.SupplierID] {
			return View{}, fault.New(422, "validation", "供应商分组不存在")
		}
		local := strings.HasPrefix(p.Kind, "local_")
		ref := credentialReference(p.ID)
		if local {
			if p.BaseURL != "" {
				return View{}, fault.New(422, "validation", "本地模型通过本地运行环境管理")
			}
			ref = ""
		} else {
			if p.BaseURL == "" {
				p.BaseURL = map[string]string{"deepseek": "https://api.deepseek.com", "openai": "https://api.openai.com/v1", "anthropic": "https://api.anthropic.com/v1", "volcengine_image": "https://ark.cn-beijing.volces.com/api/v3", "volcengine_video": "https://ark.cn-beijing.volces.com/api/v3", "autodl_video": "https://www.autodl.art"}[p.Kind]
			}
			var err error
			p.BaseURL, err = NormalizeURL(p.BaseURL)
			if err != nil {
				return View{}, err
			}
			if p.BaseURL == "" {
				return View{}, fault.New(422, "validation", "请填写供应商地址")
			}
		}
		ids, slugs := map[string]bool{}, map[string]bool{}
		models := []connectionModel{}
		for _, m := range p.Models {
			if m.ID == "" || strings.TrimSpace(m.Slug) == "" || utf8.RuneCountInString(m.Slug) > 160 || ids[m.ID] || slugs[m.Slug] {
				return View{}, fault.New(422, "validation", "同一连接中模型标识无效或重复")
			}
			ids[m.ID] = true
			slugs[m.Slug] = true
			for _, capability := range m.Capabilities {
				if !slices.Contains(allowed, capability) {
					return View{}, fault.New(422, "validation", "模型能力与接入协议不匹配")
				}
			}
			for _, category := range m.Categories {
				if !slices.ContainsFunc(categories, func(c Category) bool { return c.ID == category }) {
					return View{}, fault.New(422, "validation", "模型分类无效")
				}
			}
			models = append(models, connectionModel{ID: m.Slug, Label: m.Label, Icon: m.Icon, Capabilities: m.Capabilities, Enabled: m.Enabled})
		}
		connections = append(connections, Connection{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Icon: p.Icon, CredentialRef: ref, Enabled: p.Enabled, Models: models})
	}
	all := append([]Provider(nil), d.Providers...)
	if c.Native != nil {
		native, err := c.Native(ctx)
		if err != nil {
			return View{}, err
		}
		all = append(all, native...)
	}
	defaults := map[string]Selection{}
	validDefaults := map[string]string{}
	previous, err := c.Store.Config(ctx, "defaults", json.RawMessage(`{}`))
	if err != nil {
		return View{}, err
	}
	var old map[string]Selection
	if err := json.Unmarshal(previous.Value, &old); err != nil {
		return View{}, err
	}
	for capability, id := range d.Defaults {
		found := false
		for _, p := range all {
			for _, m := range p.Models {
				if m.ID != id {
					continue
				}
				found = true
				if RetiredKind(p.Kind) {
					continue
				}
				if !p.Enabled || !m.Enabled || !slices.Contains(m.Capabilities, capability) {
					return View{}, fault.New(422, "validation", "默认模型不支持所选用途或已停用")
				}
				kind := "model"
				if strings.HasPrefix(p.Kind, "local_") {
					kind = "local"
				}
				defaults[capability] = Selection{Kind: kind, ConnectionID: p.ID, Model: m.Slug}
				validDefaults[capability] = id
			}
		}
		if !found {
			if prior, ok := old[capability]; ok && strings.HasPrefix(prior.ConnectionID, "harness:") && id == prior.ConnectionID+"/"+prior.Model {
				defaults[capability] = prior
				validDefaults[capability] = id
			}
		}
	}
	d.Defaults = validDefaults
	updates := map[string]json.RawMessage{}
	for key, value := range map[string]any{"catalog": d, "connections": connections, "defaults": defaults} {
		data, err := json.Marshal(value)
		if err != nil {
			return View{}, err
		}
		updates[key] = data
	}
	if secret != nil {
		if len(*secret) > 16384 {
			return View{}, fault.New(422, "validation", "API Key 长度无效")
		}
		encoded, err := c.Cipher.Encrypt(*secret)
		if err != nil {
			return View{}, err
		}
		updates["credential:"+secretReference], err = json.Marshal(encoded)
		if err != nil {
			return View{}, err
		}
	}
	if err := c.Store.SaveConfigs(ctx, "catalog", expected, updates); err != nil {
		return View{}, err
	}
	return c.View(ctx)
}

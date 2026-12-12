package assetapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// A preview borrows one checked original. Thumbnail, video inspection and text
// must all recheck the same file, row and session before returning any data.
type previewSource struct {
	mediarender.Source
	filename string
}

func (a Content) openPreview(r *http.Request, account string) (previewSource, error) {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return previewSource{}, err
	}
	file, asset, err := a.Store.Content(r.Context(), account, r.PathValue("asset"))
	if err != nil {
		return previewSource{}, err
	}
	version, err := file.Stat()
	if err != nil {
		file.Close()
		return previewSource{}, err
	}
	return previewSource{filename: asset.OriginalFilename, Source: mediarender.Source{
		File: file, Owner: account, AssetID: asset.ID, Kind: asset.Kind, MIME: asset.MIMEType, Revision: asset.Revision, ByteSize: asset.ByteSize,
		Revalidate: func(ctx context.Context) error { return RevalidateOriginal(ctx, p, a.Store, file, asset, version) },
	}}, nil
}

func (a Content) renderer() *mediarender.Renderer {
	if a.Renderer != nil {
		return a.Renderer
	}
	return mediarender.New(nil)
}

const textPreviewLimit = 64 << 10

type filePreview struct {
	Kind      string  `json:"kind"`
	Text      *string `json:"text,omitempty"`
	Truncated bool    `json:"truncated"`
}

// Decode a bounded prefix with atEOF=false if the original continues. The
// decoder can then distinguish a split character from a corrupt final byte.
func decodeLegacyText(decoder *encoding.Decoder, data []byte, truncated bool) (string, error) {
	dst := make([]byte, len(data)*utf8.UTFMax)
	n, _, err := decoder.Transform(dst, data, !truncated)
	if err == transform.ErrShortSrc && truncated {
		err = nil
	}
	return string(dst[:n]), err
}

// Native text uploads are UTF-8. Imported documents may have a UTF-16 BOM or
// use GB18030. Do not turn a split UTF-8 code point into replacement text.
func decodePreview(data []byte, truncated bool) (string, error) {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return decodeLegacyText(unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder(), data, truncated)
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if truncated {
		last := len(data) - 1
		for last >= 0 && !utf8.RuneStart(data[last]) {
			last--
		}
		if last >= 0 && !utf8.FullRune(data[last:]) && utf8.Valid(data[:last]) {
			return string(data[:last]), nil
		}
	}
	if utf8.Valid(data) {
		return string(data), nil
	}
	return decodeLegacyText(simplifiedchinese.GB18030.NewDecoder(), data, truncated)
}

func describePreview(src previewSource) (filePreview, error) {
	switch src.Kind {
	case "image", "video", "audio":
		// Duration and waveform are optional. Do not advertise an absent renderer.
		return filePreview{Kind: src.Kind}, nil
	case "document":
		switch strings.ToLower(filepath.Ext(src.filename)) {
		case ".txt", ".md", ".csv", ".json":
			raw, err := io.ReadAll(io.NewSectionReader(src.File, 0, textPreviewLimit+1))
			if err != nil {
				return filePreview{}, err
			}
			truncated := len(raw) > textPreviewLimit
			text, err := decodePreview(raw[:min(len(raw), textPreviewLimit)], truncated)
			if err != nil {
				return filePreview{}, err
			}
			return filePreview{Kind: "text", Text: &text, Truncated: truncated}, nil
		}
	}
	return filePreview{Kind: "unsupported"}, nil
}

func (a Content) preview(w http.ResponseWriter, r *http.Request) error {
	account, err := owner(r, false)
	if err != nil {
		return err
	}
	src, err := a.openPreview(r, account)
	if err != nil {
		return err
	}
	defer src.File.Close()
	result, err := describePreview(src)
	if err != nil {
		return err
	}
	if err = src.Revalidate(r.Context()); err != nil {
		return err
	}
	jsonio.Write(w, http.StatusOK, result)
	return nil
}

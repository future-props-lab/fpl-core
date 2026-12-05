package videoprovider

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type DownloadOptions struct {
	MaxBytes int64
	// Empty accepts the source's supported image/video/audio result formats.
	ExpectedKind string
	Authorize    func(context.Context) error
	Transport    ResultRoundTripper
}

func (DownloadOptions) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoprovider.DownloadOptions(private)")
}
func (DownloadOptions) MarshalJSON() ([]byte, error) {
	return nil, downloadFault("private_download_options")
}

type DownloadFault struct{ Code string }

func (e *DownloadFault) Error() string         { return "video result download: " + e.Code }
func downloadFault(code string) *DownloadFault { return &DownloadFault{code} }

type downloadFacts struct {
	URL              string `json:"result_url"`
	HTTPStatus       int    `json:"http_status,omitempty"`
	Redirects        int    `json:"redirects"`
	ReadBytes        int64  `json:"read_bytes"`
	WrittenBytes     int64  `json:"written_bytes"`
	ReadSHA256       string `json:"read_sha256"`
	WrittenSHA256    string `json:"written_sha256"`
	StreamComplete   bool   `json:"stream_complete"`
	MediaValid       bool   `json:"media_valid"`
	Authorized       bool   `json:"authorized_at_return"`
	TransferVerified bool   `json:"transfer_verified"`
	Kind             string `json:"kind,omitempty"`
	MIME             string `json:"mime,omitempty"`
	Extension        string `json:"extension,omitempty"`
}

// DownloadReceipt records exactly observed and accepted bytes even on error.
// Successful does not mean fsync, durable publication, ownership or task success.
// The caller owns a private EXCL staging FD/writer and its cleanup/recovery.
type DownloadReceipt struct{ facts downloadFacts }

func (DownloadReceipt) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoprovider.DownloadReceipt(private)")
}
func (DownloadReceipt) MarshalJSON() ([]byte, error) {
	return nil, downloadFault("private_download_receipt")
}
func (r DownloadReceipt) PrivateJSON() ([]byte, error) { return json.Marshal(r.facts) }
func (r DownloadReceipt) Successful() bool {
	return r.facts.TransferVerified && r.facts.StreamComplete && r.facts.MediaValid && r.facts.Authorized && r.facts.ReadBytes == r.facts.WrittenBytes
}

// DownloadResult performs only GETs, never Submit/Poll/retry or public writes.
// There is no credential resolver/header argument: signed URLs stay private and
// no provider Authorization, cookies or referer are forwarded, even on redirects.
func DownloadResult(ctx context.Context, privateURL string, destination io.Writer, options DownloadOptions) (receipt DownloadReceipt, err error) {
	receipt.facts.URL = privateURL
	readHash, writeHash := sha256.New(), sha256.New()
	defer func() {
		receipt.facts.ReadSHA256 = hex.EncodeToString(readHash.Sum(nil))
		receipt.facts.WrittenSHA256 = hex.EncodeToString(writeHash.Sum(nil))
	}()
	if options.MaxBytes <= 0 || options.MaxBytes == int64(^uint64(0)>>1) || destination == nil || options.Authorize == nil || options.Transport == nil || options.ExpectedKind != "" && !contains(options.ExpectedKind, "image", "audio", "video") {
		return receipt, downloadFault("invalid_download_options")
	}
	ctx = context.WithValue(ctx, resultAuthorizationKey{}, options.Authorize)
	current := privateURL
	for hop := 0; hop <= 4; hop++ {
		receipt.facts.URL = current
		receipt.facts.Redirects = hop
		if e := resultAuthorized(ctx); e != nil {
			return receipt, e
		}
		u, _, e := resultURL(current)
		if e != nil {
			return receipt, e
		}
		request, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if e != nil {
			return receipt, downloadFault("invalid_result_url")
		}
		request.Header.Set("Accept-Encoding", "gzip, deflate")
		response, e := options.Transport.RoundTrip(request)
		if e != nil {
			if response != nil && response.Body != nil {
				response.Body.Close()
			}
			if authErr := resultAuthorized(ctx); authErr != nil {
				return receipt, authErr
			}
			return receipt, safeDownloadError(e, "download_network_unconfirmed")
		}
		if response == nil || response.Body == nil {
			return receipt, downloadFault("invalid_result_response")
		}
		receipt.facts.HTTPStatus = response.StatusCode
		if e = resultAuthorized(ctx); e != nil {
			response.Body.Close()
			return receipt, e
		}
		// Source httpx.Response.is_redirect covers every 3xx response, not
		// only the five automatic-follow status codes.
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			location := response.Header.Get("Location")
			closeErr := response.Body.Close()
			if e = resultAuthorized(ctx); e != nil {
				return receipt, e
			}
			if closeErr != nil {
				return receipt, downloadFault("download_close_unconfirmed")
			}
			if location == "" {
				return receipt, downloadFault("redirect_missing_location")
			}
			if hop == 4 {
				return receipt, downloadFault("redirect_limit")
			}
			next, e := url.Parse(location)
			if e != nil {
				return receipt, downloadFault("invalid_result_redirect")
			}
			current = u.ResolveReference(next).String()
			continue
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			response.Body.Close()
			return receipt, downloadFault("download_http_unconfirmed")
		}
		if declared := response.Header.Get("Content-Length"); declared != "" {
			if n, e := strconv.ParseUint(declared, 10, 64); e == nil && n > uint64(options.MaxBytes) {
				response.Body.Close()
				return receipt, downloadFault("result_size_limit")
			}
		}
		reader, decoder, e := decodedResult(response)
		if e != nil {
			response.Body.Close()
			return receipt, e
		}
		head, copyErr := copyResult(ctx, reader, destination, options.MaxBytes, &receipt.facts, readHash, writeHash)
		var decoderErr error
		if decoder != nil {
			decoderErr = decoder.Close()
		}
		closeErr := response.Body.Close()
		// Keep positive stream/MIME/hash facts even when final authorization fails.
		if receipt.facts.StreamComplete && receipt.facts.ReadBytes > 0 {
			kind, mime, extension := generatedType(head, response.Header.Get("Content-Type"))
			receipt.facts.Kind = kind
			receipt.facts.MIME = mime
			receipt.facts.Extension = extension
			receipt.facts.MediaValid = kind != "" && (options.ExpectedKind == "" || options.ExpectedKind == kind)
		}
		authErr := resultAuthorized(ctx)
		receipt.facts.Authorized = authErr == nil
		if authErr != nil {
			return receipt, authErr
		}
		if copyErr != nil {
			return receipt, copyErr
		}
		if decoderErr != nil || closeErr != nil {
			return receipt, downloadFault("download_close_unconfirmed")
		}
		if !receipt.facts.MediaValid {
			return receipt, downloadFault("unsupported_result_media")
		}
		receipt.facts.TransferVerified = true
		return receipt, nil
	}
	return receipt, downloadFault("redirect_limit")
}
func safeDownloadError(e error, fallback string) error {
	var known *DownloadFault
	if errors.As(e, &known) {
		return known
	}
	return downloadFault(fallback)
}
func decodedResult(response *http.Response) (io.Reader, io.Closer, error) {
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return response.Body, nil, nil
	case "gzip":
		r, e := gzip.NewReader(response.Body)
		if e != nil {
			return nil, nil, downloadFault("invalid_result_encoding")
		}
		return r, r, nil
	case "deflate":
		r := bufio.NewReader(response.Body)
		head, e := r.Peek(2)
		if e != nil {
			return nil, nil, downloadFault("invalid_result_encoding")
		}
		if head[0]&0x0f == 8 && (int(head[0])*256+int(head[1]))%31 == 0 {
			z, e := zlib.NewReader(r)
			if e != nil {
				return nil, nil, downloadFault("invalid_result_encoding")
			}
			return z, z, nil
		}
		f := flate.NewReader(r)
		return f, f, nil
	default:
		return nil, nil, downloadFault("unsupported_result_encoding")
	}
}
func copyResult(ctx context.Context, reader io.Reader, writer io.Writer, max int64, facts *downloadFacts, readHash, writeHash hash.Hash) ([]byte, error) {
	reader = io.LimitReader(reader, max+1)
	buffer := make([]byte, 1<<20)
	head := make([]byte, 0, 512)
	for {
		if e := resultAuthorized(ctx); e != nil {
			return head, e
		}
		n, readErr := reader.Read(buffer)
		if n < 0 || n > len(buffer) {
			return head, downloadFault("invalid_result_stream")
		}
		if n > 0 {
			chunk := buffer[:n]
			facts.ReadBytes += int64(n)
			readHash.Write(chunk)
			if len(head) < 512 {
				head = append(head, chunk[:min(n, 512-len(head))]...)
			}
			if facts.ReadBytes > max {
				return head, downloadFault("result_size_limit")
			}
			if e := resultAuthorized(ctx); e != nil {
				return head, e
			}
			written, writeErr := writer.Write(chunk)
			if written < 0 || written > len(chunk) {
				return head, downloadFault("invalid_result_writer")
			}
			facts.WrittenBytes += int64(written)
			writeHash.Write(chunk[:written])
			if writeErr != nil || written != n {
				return head, downloadFault("result_write_unconfirmed")
			}
		}
		if readErr == io.EOF {
			facts.StreamComplete = true
			return head, nil
		}
		if readErr != nil {
			return head, downloadFault("download_stream_unconfirmed")
		}
		if n == 0 {
			return head, downloadFault("download_stream_no_progress")
		}
	}
}

// The source's generated_type checks both magic and declared Content-Type.
// A file extension/URL or provider "completed" flag alone is never sufficient.
func generatedType(head []byte, contentType string) (kind, mime, extension string) {
	t := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	s := string(head)
	accepted := []string{}
	switch {
	case strings.HasPrefix(s, "\x89PNG\r\n\x1a\n"):
		kind, mime, extension = "image", "image/png", ".png"
		accepted = []string{mime}
	case strings.HasPrefix(s, "\xff\xd8\xff"):
		kind, mime, extension = "image", "image/jpeg", ".jpg"
		accepted = []string{mime}
	case len(head) >= 12 && strings.HasPrefix(s, "RIFF") && s[8:12] == "WEBP":
		kind, mime, extension = "image", "image/webp", ".webp"
		accepted = []string{mime}
	case len(head) >= 12 && strings.HasPrefix(s, "RIFF") && s[8:12] == "WAVE":
		kind, mime, extension = "audio", "audio/wav", ".wav"
		accepted = []string{mime, "audio/x-wav", "audio/wave"}
	case strings.HasPrefix(s, "GIF87a") || strings.HasPrefix(s, "GIF89a"):
		kind, mime, extension = "image", "image/gif", ".gif"
		accepted = []string{mime}
	case strings.HasPrefix(s, "ID3") || len(head) >= 2 && head[0] == 0xff && head[1]&0xe0 == 0xe0:
		kind, mime, extension = "audio", "audio/mpeg", ".mp3"
		accepted = []string{mime, "audio/mp3"}
	case len(head) > 4 && strings.Contains(s[4:min(len(head), 16)], "ftyp"):
		if contains(t, "audio/mp4", "audio/x-m4a", "audio/m4a") {
			kind, mime, extension = "audio", "audio/mp4", ".m4a"
			accepted = []string{mime, "audio/x-m4a", "audio/m4a"}
		} else {
			kind, mime, extension = "video", "video/mp4", ".mp4"
			if t == "video/quicktime" {
				mime, extension = t, ".mov"
			}
			accepted = []string{mime}
		}
	case strings.HasPrefix(s, "\x1aE\xdf\xa3"):
		kind, mime, extension = "video", "video/webm", ".webm"
		accepted = []string{mime}
	case strings.HasPrefix(s, "OggS"):
		kind, mime, extension = "audio", "audio/ogg", ".ogg"
		accepted = []string{mime, "application/ogg"}
	}
	if !contains(t, accepted...) {
		return "", "", ""
	}
	return kind, mime, extension
}

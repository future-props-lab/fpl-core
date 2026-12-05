package sourceimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

var ErrAssetsCustodyPending = errors.New("原件已有未完成迁入回执；禁止重新读取或重放")

// These are private maintenance messages, not HTTP DTOs or application grants.
// A trusted adapter maps the facts to its custody store; sourceimport imports
// no target persistence implementation.
type AssetsCustodyFact struct {
	Source                                AssetsSourceFingerprint
	PlanSHA256, OwnerID, Table, RowSHA256 string
	KnownTable                            bool
	TypedRow                              []byte
}

func (AssetsCustodyFact) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private source custody fact")
}
func (AssetsCustodyFact) MarshalJSON() ([]byte, error) { return nil, assetsInvalid() }

type AssetsCustodyInput struct {
	Source                                  AssetsSourceFingerprint
	PlanSHA256, OwnerID, RequestID, AssetID string
	Filename, MIME, SHA256, AssetRowSHA256  string
	ByteSize, MaxBytes                      int64
	// Disposition remains quarantine. Candidates never become live grants.
	Disposition                        string
	RawAsset, RawPlacement, RawHistory []byte
}

func (AssetsCustodyInput) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private source original import input")
}
func (AssetsCustodyInput) MarshalJSON() ([]byte, error) { return nil, assetsInvalid() }

type AssetsCustodyReceipt struct {
	RequestID, AssetID, State string
}

func (AssetsCustodyReceipt) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private source custody receipt")
}

// LookupCustody must check the complete input binding, not just RequestID.
// found includes pending/unknown/rolled-back receipts: ordinary retries never
// reread the FD. Only an explicit AssetsCustodyContinuation live permit can
// continue an audited admitted input; it cannot turn unknown into missing.
// ImportCustody must durably retain its own receipt and independently verify
// complete bytes/SHA/FD version before publication. Errors may accompany a real
// completed or unknown result; the caller must keep that receipt available.
type AssetsCustodyTarget interface {
	LookupCustody(context.Context, AssetsCustodyInput) (AssetsCustodyReceipt, bool, error)
	ImportCustody(context.Context, AssetsCustodyInput, *os.File) (AssetsCustodyReceipt, error)
}
type AssetsCustodyProgress struct {
	Existing, Submitted int
	Last                AssetsCustodyReceipt
}

func (AssetsCustodyProgress) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private source custody progress")
}

func (AssetsCustodyReceipt) MarshalJSON() ([]byte, error)  { return nil, assetsInvalid() }
func (AssetsCustodyProgress) MarshalJSON() ([]byte, error) { return nil, assetsInvalid() }

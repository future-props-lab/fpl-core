package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type historyRequest struct {
	CoreRoot       string                      `json:"core_root"`
	IdentitySHA256 string                      `json:"identity_sha256"`
	SourceOwner    string                      `json:"source_owner"`
	SnapshotRoot   string                      `json:"snapshot_root"`
	Manifest       sourcebusiness.FileEvidence `json:"manifest"`
	SourceRevision string                      `json:"source_revision"`
}
type historyMarker struct {
	Version                                                         int
	RootOwnerSHA256, IdentitySHA256, ManifestSHA256, SourceRevision string
}
type historyReport struct {
	OK        bool                                         `json:"ok"`
	Activated bool                                         `json:"activated"`
	State     string                                       `json:"state"`
	Phase     string                                       `json:"phase,omitempty"`
	Archives  map[string]sourcebusiness.TreeArchiveReceipt `json:"archives,omitempty"`
}

func preserveCoreHistory(ctx context.Context, q historyRequest, checkRequest func() error) (result historyReport, resultErr error) {
	result.State = "unconfirmed"
	result.Phase = "profile"
	if q.SourceRevision != sourceimport.AssetsSourceRevision || q.CoreRoot == "" || q.SourceOwner == "" {
		return result, errStage
	}
	profile, err := tenants.OpenSourceImportProfile(ctx, q.CoreRoot, q.SourceOwner, q.IdentitySHA256)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, profile.Close()) }()
	check := func() error {
		if err := checkRequest(); err != nil {
			return err
		}
		return profile.CheckStaging(ctx)
	}
	if err = check(); err != nil {
		return result, err
	}
	owner, err := privatefile.Read(filepath.Join(q.CoreRoot, "owner.json"), 4096)
	if err != nil {
		return result, err
	}
	ownerHash := sha256.Sum256(owner)
	marker := historyMarker{1, hex.EncodeToString(ownerHash[:]), q.IdentitySHA256, q.Manifest.SHA256, q.SourceRevision}
	destination := filepath.Join(q.CoreRoot, "source-history")
	if _, err = os.Lstat(destination); os.IsNotExist(err) {
		if err = os.Mkdir(destination, 0700); err != nil {
			return result, err
		}
		if err = privatefile.JSON(filepath.Join(destination, "origin.json"), marker); err != nil {
			return result, err
		}
	} else if err != nil {
		return result, err
	} else {
		if _, err = privatefile.CheckRoot(destination); err != nil {
			return result, err
		}
		raw, err := privatefile.Read(filepath.Join(destination, "origin.json"), 16<<10)
		if err != nil {
			return result, err
		}
		var prior historyMarker
		if decodeObject(raw, &prior) != nil || prior != marker {
			return result, errStage
		}
	}
	result.Archives = map[string]sourcebusiness.TreeArchiveReceipt{}
	for _, service := range []string{"models", "integrations", "amadeus", "rendering"} {
		result.Phase = service
		if err = check(); err != nil {
			return result, err
		}
		contract := sourcebusiness.TreeContract{Provider: "fpl-core-" + service + "-history", SourceRevision: q.SourceRevision, RootRelative: ".runtime/independent-services/targets/" + service, Exclude: []string{".service.lock"}, MaximumFiles: 50_000, MaximumBytes: 32 << 30, MaximumFileBytes: 16 << 30}
		archive, err := sourcebusiness.PreserveTree(ctx, contract, sourcebusiness.TreeRequest{SnapshotRoot: q.SnapshotRoot, Manifest: q.Manifest, Destination: filepath.Join(destination, service)})
		if err != nil {
			return result, err
		}
		result.Archives[service] = archive
		if err = privatefile.JSON(filepath.Join(destination, "progress.json"), result); err != nil {
			return result, err
		}
	}
	result.Phase = "final_binding"
	if err = check(); err != nil {
		return result, err
	}
	// Reconcile only the same completed component set, preserving any conflict.
	if raw, e := privatefile.Read(filepath.Join(destination, "receipt.json"), 64<<10); e == nil {
		var prior historyReport
		if decodeObject(raw, &prior) != nil || !reflect.DeepEqual(prior.Archives, result.Archives) || !prior.OK || prior.State != "history_preserved_only" {
			return result, errStage
		}
	} else if !os.IsNotExist(e) {
		return result, e
	}
	result.OK = true
	result.State = "history_preserved_only"
	result.Phase = ""
	if err = privatefile.JSON(filepath.Join(destination, "receipt.json"), result); err != nil {
		return result, err
	}
	return result, nil
}
func runPreserveHistory(ctx context.Context, args []string, out io.Writer) int {
	report := historyReport{State: "unconfirmed", Phase: "request"}
	defer func() { json.NewEncoder(out).Encode(report) }()
	fs := flag.NewFlagSet("preserve-history", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("request", "", "explicit private approved history request")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *path == "" {
		return 1
	}
	held, err := openHeld(*path, 32<<10)
	if err != nil {
		return 1
	}
	defer held.Close()
	raw, err := held.Read()
	if err != nil {
		return 1
	}
	var q historyRequest
	if decodeObject(raw, &q) != nil {
		return 1
	}
	report, err = preserveCoreHistory(ctx, q, held.Check)
	if err != nil {
		report.OK = false
		return 1
	}
	return 0
}

func decodeObject(raw []byte, out any) error {
	if !utf8.Valid(raw) {
		return errStage
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if uniqueRequest(d, 0) != nil {
		return errStage
	}
	if _, err := d.Token(); err != io.EOF {
		return errStage
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return errStage
	}
	return nil
}

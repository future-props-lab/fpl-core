package migrationassets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/custody"
)

func metadataFixture(t *testing.T) (synthetic, destination, *MetadataReader) {
	t.Helper()
	source, dst := sourceFixture(t, false), targets(t)
	if _, err := dst.service.Run(background, source.plan, source.request, 1<<30); err != nil {
		t.Fatal(err)
	}
	r, err := NewMetadataReader(dst.custody)
	if err != nil {
		t.Fatal(err)
	}
	return source, dst, r
}

func TestMetadataFromActualSourceReaderAndCustodyPreservesPrivateRow(t *testing.T) {
	source, dst, reader := metadataFixture(t)
	// Metadata must remain usable without reopening frozen originals. This
	// adapter does not validate media bytes or produce a content capability.
	for _, path := range source.originals {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{assetA, assetA2} {
		m, err := reader.Lookup(background, ownerA, id)
		if err != nil {
			t.Fatal(err)
		}
		alias, err := dst.custody.InspectAlias(background, ownerA, id)
		if err != nil {
			t.Fatal(err)
		}
		var history struct{ AssetRow json.RawMessage }
		if err = json.Unmarshal(alias.RawHistory, &history); err != nil {
			t.Fatal(err)
		}
		var first assets.Asset
		err = m.WithPrivate(background, func(a assets.Asset, row []byte, e MetadataEvidence) error {
			first = a
			if a.ID != id || a.OwnerID != ownerA || a.StorageKey != "key-"+id || a.StorageVersion != 2 || a.ByteSize != source.size || a.MIMEType != "text/plain" || a.CreatedAt != "2026-01-01 12:34:56.123456" {
				t.Fatal("private source fields lost")
			}
			if id == assetA && (!a.ProjectID.Valid || a.ProjectID.String != "visual-owned" || a.VideoProjectID.Valid) {
				t.Fatal("visual scope lost")
			}
			if id == assetA2 && (!a.VideoProjectID.Valid || a.VideoProjectID.String != "video-owned" || a.ProjectID.Valid) {
				t.Fatal("video scope lost")
			}
			if !bytes.Equal(row, history.AssetRow) || e.ContentSHA256 != source.sha || e.PlanSHA256 != source.plan.Summary().PlanSHA256 || e.Source != alias.Source || e.ByteSize != source.size {
				t.Fatal("source envelope binding changed")
			}
			if _, err := json.Marshal(e); !errors.Is(err, ErrMetadata) {
				t.Fatal("private evidence serialized")
			}
			row[0] ^= 1
			a.DisplayName = "mutated borrowed copy"
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = m.WithPrivate(background, func(a assets.Asset, row []byte, _ MetadataEvidence) error {
			if a != first || !bytes.Equal(row, history.AssetRow) {
				t.Fatal("callback changed immutable metadata")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err = json.Marshal(m); !errors.Is(err, ErrMetadata) {
			t.Fatal("metadata capability serialized")
		}
		if strings.Contains(fmt.Sprintf("%+v", m), id) {
			t.Fatal("metadata log leaked private ID")
		}
	}
	for _, q := range [][2]string{{ownerB, assetA}, {ownerA, assetB}, {ownerA, "../bad"}, {"", assetA}} {
		if _, err := reader.Lookup(background, q[0], q[1]); err == nil {
			t.Fatal("invalid owner or ID accepted", q)
		}
	}
	if queryCount(t, dst.custodyRoot, "custody_provider_projections") != 0 || queryCount(t, dst.custodyRoot, "custody_original_validations") != 0 {
		t.Fatal("metadata read created content scope")
	}
}

func TestMetadataRechecksClosedStoreCancellationAndCallbackError(t *testing.T) {
	_, dst, reader := metadataFixture(t)
	m, err := reader.Lookup(background, ownerA, assetA)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.WithPrivate(background, nil); !errors.Is(err, ErrMetadata) {
		t.Fatal("nil callback accepted")
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	called := false
	if err = m.WithPrivate(ctx, func(assets.Asset, []byte, MetadataEvidence) error { called = true; return nil }); !errors.Is(err, context.Canceled) || called {
		t.Fatal("cancelled metadata used", err)
	}
	sentinel := errors.New("synthetic provider commit outcome unknown")
	err = m.WithPrivate(background, func(assets.Asset, []byte, MetadataEvidence) error {
		if err := dst.custody.Close(); err != nil {
			t.Fatal(err)
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || !errors.Is(err, ErrMetadata) {
		t.Fatal("callback or late invalidation lost", err)
	}
	if err = m.WithPrivate(background, func(assets.Asset, []byte, MetadataEvidence) error { t.Fatal("closed store used"); return nil }); err == nil {
		t.Fatal("closed store accepted")
	}
	for _, r := range []*MetadataReader{nil, {}, {store: &custody.Store{}}} {
		if _, err := r.Lookup(background, ownerA, assetA); !errors.Is(err, ErrMetadata) {
			t.Fatal("uninitialized reader accepted")
		}
	}
	if _, err = NewMetadataReader(nil); !errors.Is(err, ErrMetadata) {
		t.Fatal("nil store accepted")
	}
	if err = (Metadata{}).WithPrivate(background, func(assets.Asset, []byte, MetadataEvidence) error { t.Fatal("zero metadata used"); return nil }); !errors.Is(err, ErrMetadata) {
		t.Fatal("zero capability accepted")
	}
}

func TestMetadataRejectsRehashedUnknownOrInconsistentSourceEnvelopes(t *testing.T) {
	_, dst, _ := metadataFixture(t)
	original, err := dst.custody.InspectAlias(background, ownerA, assetA)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []struct {
		name  string
		apply func(*custody.Alias)
	}{
		{"other owner", func(a *custody.Alias) { a.Owner = ownerB }},
		{"wrong source", func(a *custody.Alias) { a.Source.Revision = strings.Repeat("a", 40) }},
		{"changed history", func(a *custody.Alias) { a.RawHistory = append(a.RawHistory, ' ') }},
		{"changed content length", func(a *custody.Alias) { a.Blob.ByteSize++ }},
		{"wrong name", func(a *custody.Alias) { a.Filename = "different.txt" }},
		{"unknown placement", func(a *custody.Alias) {
			a.RawPlacement = []byte(`{"other":{"type":"null","value":""}}`)
			a.Source.PlacementSHA256 = digest(a.RawPlacement)
		}},
		{"duplicate history", func(a *custody.Alias) {
			a.RawHistory = append([]byte(`{"Format":"bad",`), a.RawHistory[1:]...)
			a.Source.HistorySHA256 = digest(a.RawHistory)
		}},
		{"unknown history", func(a *custody.Alias) {
			a.RawHistory = append([]byte(`{"unrecognized":true,`), a.RawHistory[1:]...)
			a.Source.HistorySHA256 = digest(a.RawHistory)
		}},
	} {
		t.Run(mutate.name, func(t *testing.T) {
			a := original
			a.RawHistory = bytes.Clone(a.RawHistory)
			a.RawPlacement = bytes.Clone(a.RawPlacement)
			mutate.apply(&a)
			if _, _, _, err := metadataAlias(a, ownerA, assetA); !errors.Is(err, ErrMetadata) {
				t.Fatal("inconsistent envelope accepted", err)
			}
		})
	}
	// A row with recomputed hashes still cannot invent an unsupported storage
	// version, a second project owner, or noncanonical typed values.
	for _, change := range []struct {
		column string
		cell   metadataCell
	}{
		{"storage_version", metadataCell{"integer", "3"}},
		{"revision", metadataCell{"integer", "01"}},
		{"galgame_project_id", metadataCell{"text", base64.StdEncoding.EncodeToString([]byte("other-project"))}},
		{"storage_key", metadataCell{"text", base64.StdEncoding.EncodeToString([]byte("../outside"))}},
		{"folder_id", metadataCell{"null", "not-null"}},
		{"display_name", metadataCell{"text", "/w=="}},
	} {
		t.Run(change.column, func(t *testing.T) {
			a := original
			var history metadataHistory
			if json.Unmarshal(a.RawHistory, &history) != nil {
				t.Fatal("fixture history")
			}
			var row metadataRow
			if json.Unmarshal(history.AssetRow, &row) != nil {
				t.Fatal("fixture row")
			}
			row.Cells[change.column] = change.cell
			canonical, _ := json.Marshal(struct {
				RowID *int64
				Cells map[string]metadataCell
			}{row.RowID, row.Cells})
			row.SHA256 = digest(canonical)
			a.Source.AssetRowSHA256 = row.SHA256
			history.AssetRow, _ = json.Marshal(row)
			a.RawHistory, _ = json.Marshal(history)
			a.Source.HistorySHA256 = digest(a.RawHistory)
			var placement map[string]metadataCell
			json.Unmarshal(a.RawPlacement, &placement)
			if _, ok := placement[change.column]; ok {
				placement[change.column] = change.cell
			}
			a.RawPlacement, _ = json.Marshal(placement)
			a.Source.PlacementSHA256 = digest(a.RawPlacement)
			if _, _, _, err := metadataAlias(a, ownerA, assetA); !errors.Is(err, ErrMetadata) {
				t.Fatal("invented row accepted", err)
			}
		})
	}
	// Decoder rejects duplicate aliases, JSON null, extra/trailing content and
	// noncanonical base64 before it can supply a private source fact.
	for _, raw := range []string{`{"type":"text","Type":"text","value":"YQ=="}`, `{"type":null,"value":""}`, `{"type":"text","value":"YQ==","extra":1}`, `{"type":"text","value":"YQ=="} {}`} {
		var cell metadataCell
		if metadataDecode([]byte(raw), 1024, &cell) == nil {
			t.Fatal("malformed cell accepted", raw)
		}
	}
	for _, raw := range []string{"YQ", "YQ==\n", "YR=="} {
		if _, err := (metadataCell{"text", raw}).text(); err == nil {
			t.Fatal("noncanonical base64 accepted")
		}
	}
	if reflect.DeepEqual(original.Source, custody.SourceEvidence{}) {
		t.Fatal("missing actual source evidence")
	}
}

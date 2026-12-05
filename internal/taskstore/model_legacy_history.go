package taskstore

import (
	"context"
	"fmt"
)

// LegacyModelHistory is account-private evidence. Explicit byte access is for
// offline maintenance only: original snapshots may contain provider secrets.
// Never serialize it into a public Task or an HTTP response.
type LegacyModelHistory struct {
	record     legacyModelArchive
	archiveSHA string
}

func (LegacyModelHistory) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private legacy model history>")
}
func (LegacyModelHistory) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("private legacy model history cannot be serialized")
}
func (h LegacyModelHistory) OriginalTask() []byte {
	return append([]byte(nil), h.record.OriginalTask...)
}
func (h LegacyModelHistory) OriginalOutcome() []byte {
	return append([]byte(nil), h.record.OriginalOutcome...)
}
func (h LegacyModelHistory) ArchiveSHA256() string { return h.archiveSHA }

// LegacyModelHistory reads existing evidence even when SQL is unavailable. It
// cannot turn history into a claim, restore a worker or continue a conversion.
func (s *Store) LegacyModelHistory(ctx context.Context, id string) (LegacyModelHistory, error) {
	if ctx.Err() != nil {
		return LegacyModelHistory{}, ctx.Err()
	}
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	dir, err := s.legacyModelDirectory()
	if err != nil {
		return LegacyModelHistory{}, err
	}
	defer dir.Close()
	name, err := s.legacyModelFile(id)
	if err != nil {
		return LegacyModelHistory{}, err
	}
	record, raw, err := readLegacyModelArchive(ctx, dir, name)
	if err != nil {
		return LegacyModelHistory{}, err
	}
	if record.TaskID != id {
		return LegacyModelHistory{}, legacyModelProblem("legacy_model_archive_conflict")
	}
	if ctx.Err() != nil {
		return LegacyModelHistory{}, ctx.Err()
	}
	return LegacyModelHistory{record: record, archiveSHA: legacyModelHash(raw)}, nil
}

package taskstore

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type integrationObservationFile struct {
	Schema  int             `json:"schema_version"`
	TaskID  string          `json:"task_id"`
	Binding string          `json:"task_binding"`
	Report  json.RawMessage `json:"report"`
}

func (s *Store) integrationObservationPath(id string) (string, error) {
	if _, err := integrationAttemptKey(id); err != nil {
		return "", err
	}
	return filepath.Join(s.root, ".integration-observation-v1-"+id+".json"), nil
}

func (s *Store) readIntegrationObservation(id, binding string) (json.RawMessage, error) {
	path, err := s.integrationObservationPath(id)
	if err != nil {
		return nil, err
	}
	raw, err := privatefile.Read(path, maxIntegrationReport+1024)
	if err != nil {
		return nil, err
	}
	var file integrationObservationFile
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&file) != nil || decoder.Decode(new(any)) != io.EOF || file.Schema != 1 || file.TaskID != id || file.Binding != binding || len(file.Report) > maxIntegrationReport || !json.Valid(file.Report) {
		return nil, fault.New(409, "integration_observation_conflict", "私有观察文件不可识别或绑定冲突；保留原件待核对")
	}
	return file.Report, nil
}

// Caller holds outcomeMu; the worker lock prevents another service instance
// from adopting this account directory. Existing files are never overwritten.
func (s *Store) retainIntegrationObservation(id, binding string, report json.RawMessage) error {
	previous, err := s.readIntegrationObservation(id, binding)
	if err == nil {
		a, e1 := fingerprint(previous)
		b, e2 := fingerprint(report)
		if e1 != nil || e2 != nil || a != b {
			return fault.New(409, "integration_observation_conflict", "任务已保留其他实际观察；不会覆盖")
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	path, err := s.integrationObservationPath(id)
	if err != nil {
		return err
	}
	return privatefile.JSON(path, integrationObservationFile{Schema: 1, TaskID: id, Binding: binding, Report: report})
}

func (s *Store) removeIntegrationObservation(id, binding string) error {
	if _, err := s.readIntegrationObservation(id, binding); err != nil && !os.IsNotExist(err) {
		return err
	}
	path, err := s.integrationObservationPath(id)
	if err != nil {
		return err
	}
	// The shared journal removal fsyncs the private account directory.
	return s.removeOutcome(path)
}

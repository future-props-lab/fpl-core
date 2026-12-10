package videoresult

import (
	"context"
	"encoding/base64"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
	"io"
	"strings"
)

// SlotID gives multiple immutable results separate durable staging receipts.
// It is derived by the execution owner; it is never accepted as user authority.
func SlotID(task, slot string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-core/model-result-slot/v1/"+task+"/"+slot)).String()
}

// MaterializeStream reuses the existing private retention/publication journal.
// Base64 encoding/decoding is streamed through a pipe, never buffered as a video.
func (s *Stager) MaterializeStream(ctx context.Context, task, application, slot, mime string, input io.Reader, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	summary, err := s.RetainStream(ctx, task, application, slot, mime, input, auth, observe)
	if err != nil {
		return protocol.Resource{}, err
	}
	return s.RecoverSelectedInline(ctx, SlotID(task, slot), application, summary, auth, observe)
}

// RetainStream durably retains a partial remote artifact without publishing it.
// Only an independently confirmed final artifact may be materialized.
func (s *Stager) RetainStream(ctx context.Context, task, application, slot, mime string, input io.Reader, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (providerresult.InlineSummary, error) {
	if !validTask(task) || slot == "" || !inlineMIME.MatchString(mime) {
		return providerresult.InlineSummary{}, problem("invalid_materialization_binding")
	}
	id := SlotID(task, slot)
	sink, e := s.BindInline(ctx, id, application, auth, observe)
	if e != nil {
		return providerresult.InlineSummary{}, e
	}
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(writer, strings.NewReader("data:"+mime+";base64,"))
		if err == nil {
			enc := base64.NewEncoder(base64.StdEncoding, writer)
			_, err = io.Copy(enc, input)
			if err == nil {
				err = enc.Close()
			}
		}
		writer.CloseWithError(err)
	}()
	retained, err := sink.RetainInline(ctx, reader)
	reader.CloseWithError(err)
	if err != nil {
		if closer, ok := input.(io.Closer); ok {
			closer.Close()
		}
	}
	<-done
	if err != nil {
		return providerresult.InlineSummary{}, err
	}
	summary := retained.Summary()
	return summary, nil
}

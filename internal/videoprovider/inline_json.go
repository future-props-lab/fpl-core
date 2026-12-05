package videoprovider

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
)

func readInlineResponse(ctx context.Context, input io.Reader, sink InlineSink) (map[string]any, error) {
	return providerresult.ReadObject(ctx, input, sink, "results", "outputs")
}

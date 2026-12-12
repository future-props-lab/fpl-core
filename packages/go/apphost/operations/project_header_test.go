package operations

import (
	"bufio"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

func TestOptionalProjectRequestID(t *testing.T) {
	const name = "X-FPL-Operation-ID"
	for _, tt := range []struct {
		name   string
		values []string
		valid  bool
	}{
		{"absent", nil, true},
		{"explicit empty", []string{""}, false},
		{"spaces", []string{" \t "}, false},
		{"unicode space", []string{"　"}, false},
		{"duplicate", []string{"one", "one"}, false},
		{"first empty", []string{"", "valid"}, false},
		{"two IDs", []string{"one", "two"}, false},
		{"invalid UTF-8", []string{"\xff"}, false},
		{"opaque", []string{"one, two"}, true},
		{"limit", []string{strings.Repeat("号", 64)}, true},
		{"too long", []string{strings.Repeat("x", 65)}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := "POST / HTTP/1.1\r\nHost: fixture.invalid\r\n"
			for _, v := range tt.values {
				raw += name + ": " + v + "\r\n"
			}
			req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw + "\r\n")))
			if err != nil {
				t.Fatal(err)
			}
			got, err := ProjectRequestID(req.Header)
			chosen, chooseErr := ProjectRequestIDOrNew(req.Header)
			if tt.valid {
				if err != nil || got != req.Header.Get(name) {
					t.Fatal("changed valid header", got, err)
				}
				if chooseErr != nil || (got != "" && chosen != got) {
					t.Fatal("changed supplied operation ID", chosen, chooseErr)
				}
				if got == "" {
					another, err := ProjectRequestIDOrNew(req.Header)
					if err != nil || another == chosen || uuid.Validate(chosen) != nil || req.Header.Get(name) != "" {
						t.Fatal("missing header must allocate independent IDs without changing the request")
					}
				}
				return
			}
			var problem *fault.Error
			if chosen != "" || !errors.As(chooseErr, &problem) || problem.Status != 422 {
				t.Fatalf("replaced invalid creation header: %q %v", chosen, chooseErr)
			}
			if got != "" || !errors.As(err, &problem) || problem.Status != 422 || problem.Code != "validation_error" {
				t.Fatalf("expected invalid creation header: %q %v", got, err)
			}
		})
	}
}

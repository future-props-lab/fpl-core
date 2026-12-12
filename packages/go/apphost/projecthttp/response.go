// Package projecthttp handles the JSON boundary of workshop project routes.
// Route registration, data types and access to the store belong to the host.
package projecthttp

import (
	"errors"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// WriteRead rechecks the original session after a possibly blocking lookup,
// before returning project data or a lookup error to the caller.
func WriteRead(w http.ResponseWriter, r *http.Request, actor apphost.Principal, value any, lookupErr error) error {
	if err := actor.Refresh(r.Context()); err != nil {
		return err
	}
	if lookupErr != nil {
		return lookupErr
	}
	jsonio.Write(w, http.StatusOK, value)
	return nil
}

// WriteEdit treats a conflict carrying the current snapshot as a read.
// The provider owns write authorization. Do not turn a successful commit
// into a retryable failure by refreshing again after the write.
func WriteEdit(w http.ResponseWriter, r *http.Request, actor apphost.Principal, value any, editErr error) error {
	if editErr != nil {
		var issue *fault.Error
		if errors.As(editErr, &issue) && len(issue.Current) > 0 {
			return WriteRead(w, r, actor, nil, editErr)
		}
		return editErr
	}
	jsonio.Write(w, http.StatusOK, value)
	return nil
}

// WriteDeletion is for providers whose success result is {"deleted": true}.
func WriteDeletion(w http.ResponseWriter, r *http.Request, actor apphost.Principal, err error) error {
	return WriteEdit(w, r, actor, map[string]bool{"deleted": true}, err)
}

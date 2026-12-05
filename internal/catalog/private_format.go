package catalog

import (
	"fmt"
	"io"
)

// Stringer protects ordinary text verbs only. Formatter also protects an
// accidental numeric/hex diagnostic from traversing private source fields.
func (SourceSnapshot) Format(state fmt.State, _ rune) {
	io.WriteString(state, "private Models catalog snapshot")
}
func (*LegacyImportPlan) Format(state fmt.State, _ rune) {
	io.WriteString(state, "private planned Models catalog import")
}

package protocol

import (
	"strings"
	"testing"
)

func TestPublicTaskErrorPreservesApprovedReasonsNotRawDriverErrors(t *testing.T) {
	public := (&TaskError{Code: "upstream_rejected", Message: "seconds must be 4 to 15; Bearer SECRET https://private.invalid/result"}).PublicMessage()
	if !strings.Contains(public, "4 to 15") || strings.Contains(public, "SECRET") || strings.Contains(public, "private.invalid") {
		t.Fatal(public)
	}
	private := (&TaskError{Code: "custom_driver", Message: "private raw driver text"}).PublicMessage()
	if strings.Contains(private, "private") || !strings.Contains(private, "custom_driver") {
		t.Fatal(private)
	}
}

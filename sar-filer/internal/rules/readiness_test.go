package rules

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
)

// A ready draft must serialise issues as [] (the draft page iterates it).
func TestReadyDraftHasEmptyIssueList(t *testing.T) {
	r := Check(sample.Complete(sample.CaseC1042()))
	if !r.Ready {
		t.Fatalf("sample case not ready: %+v", r.Issues)
	}
	b, _ := json.Marshal(r)
	if !strings.Contains(string(b), `"issues":[]`) {
		t.Fatalf("want issues: [], got %s", b)
	}
}

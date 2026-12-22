package sarxml

import (
	"strings"
	"testing"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
)

func TestBuildSampleCasePassesSchema(t *testing.T) {
	bank := sample.ExampleCommunityBank(t.TempDir())
	f := &model.Filing{CaseID: "C-1042", Type: "initial", Fields: sample.Complete(sample.CaseC1042())}
	if r := rules.Check(f.Fields); !r.Ready {
		t.Fatalf("expected ready, got %+v", r.Issues)
	}
	now := time.Date(2026, 12, 19, 16, 15, 32, 0, time.UTC)
	b, err := Build(bank, f, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.FileName != "SARXST.20261219T161532.ECB01.xml" {
		t.Errorf("file name %s", b.FileName)
	}
	if len(b.SHA256) != 64 {
		t.Errorf("sha %s", b.SHA256)
	}
	x := string(b.XML)
	for _, want := range []string{"<fc2:FormTypeCode>SARX</fc2:FormTypeCode>", "RawEntityIndividualLastName>Pike<", "TotalSuspiciousAmountText>48600<", "SuspiciousActivitySubtypeID>114<", "PBSA8180"} {
		if !strings.Contains(x, want) {
			t.Errorf("xml missing %s", want)
		}
	}
}

// FinCEN requires 25 or more fake reports to pass in its test system. This
// builds 25 varied reports and checks each one against the official schema.
func TestTwentyFiveFakeReports(t *testing.T) {
	bank := sample.PeachtreeSavings(t.TempDir())
	for i := 0; i < 25; i++ {
		fields := sample.Complete(sample.CaseC1042())
		if i%3 == 0 {
			fields = sample.Complete(sample.CaseC0951())
		}
		if i%5 == 0 {
			fields = sample.Complete(sample.CaseC0988())
		}
		f := &model.Filing{CaseID: "TEST-" + string(rune('A'+i)), Type: "initial", Fields: fields}
		if _, err := Build(bank, f, time.Now()); err != nil {
			t.Fatalf("report %d: %v", i, err)
		}
	}
}

func TestValidateRejectsGarbage(t *testing.T) {
	if err := Validate([]byte("<nope/>")); err == nil {
		t.Fatal("expected error")
	}
}

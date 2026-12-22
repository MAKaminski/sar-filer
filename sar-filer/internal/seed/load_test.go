package seed

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/db"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

func TestShiftFields(t *testing.T) {
	f := shiftFields(sample.CaseC1042(), 21)
	if n := f["narrative.text"].Value.(string); !strings.Contains(n, "Between 2026-11-24 and 2026-12-22,") || !strings.Contains(n, "on 2026-12-11.") {
		t.Errorf("narrative: %s", n)
	}
	if f["activity.date_from"].Value != "2026-11-24" || f["subjects[0].tin"].Value != "000-00-4410" {
		t.Errorf("fields: %v %v", f["activity.date_from"].Value, f["subjects[0].tin"].Value)
	}
	if e := f["subjects[0].last_name"].Evidence[0]; e != "load:kyc_2027-01-09.csv#row=812" {
		t.Errorf("evidence: %s", e)
	}
	if d := shiftFields(sample.CaseC0951(), 21)["subjects[0].dob"].Value; d != "1990-02-11" {
		t.Errorf("date of birth moved: %v", d)
	}
}

// Whatever day the demo resets, the example deadlines are the same distance away.
func TestLoadKeepsDeadlinesAhead(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := db.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	u, _ := url.Parse(base)
	u.Path = "/sar_seed_test"
	want := map[string]int{"C-0930": 3, "C-1042": 23, "C-0988": 38, "C-1051": 9, "C-1056": 21, "C-1060": 28}
	for _, day := range []string{"2026-12-22", "2027-01-12", "2027-06-30"} {
		// Its own database: other packages' tests drop the shared one's schema.
		for _, q := range []string{`drop database if exists sar_seed_test with (force)`, `create database sar_seed_test`} {
			if _, err := admin.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		pool, err := db.Open(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
		now, _ := time.Parse("2006-01-02 15:04", day+" 08:00")
		svc := api.NewService(store.New(pool), secrets.Default())
		svc.AllowLocalInProduction = true
		svc.Now = func() time.Time { return now }
		out, err := Load(ctx, svc, t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", day, err)
		}
		cases, _, err := svc.Store.ListCases(ctx, store.CaseFilter{BankID: out["bank"], Group: "all"})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for _, c := range cases {
			if c.DueAt != nil {
				got[c.CaseID] = int(c.DueAt.Sub(now.Truncate(24*time.Hour)).Hours() / 24)
			}
		}
		t.Logf("%s: days left %v", day, got)
		for id, n := range want {
			if got[id] != n {
				t.Errorf("%s: %s has %d days left, want %d", day, id, got[id], n)
			}
		}
		pool.Close()
	}
}

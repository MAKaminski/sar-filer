package transport

import (
	"context"
	"testing"
)

func TestLocalRoundTrip(t *testing.T) {
	l := &Local{Dir: t.TempDir(), Inbox: "inbox", Acks: "acks"}
	ctx := context.Background()
	if _, err := l.Send(ctx, "SARXST.20261219T161532.ECB01.xml", []byte("<x/>")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Send(ctx, "SARXST.SIMULATE-REJECT.ECB01.xml", []byte("<y/>")); err != nil {
		t.Fatal(err)
	}
	acks, err := l.ListAcks(ctx, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 2 {
		t.Fatalf("want 2 acks, got %d", len(acks))
	}
	for _, a := range acks {
		p, err := ParseAck(a.Name, a.Body)
		if err != nil {
			t.Fatalf("%s: %v", a.Name, err)
		}
		switch p.FileName {
		case "SARXST.20261219T161532.ECB01.xml":
			if !p.Accepted || len(p.BSAID) != 14 {
				t.Errorf("want accepted with BSA ID, got %+v", p)
			}
		case "SARXST.SIMULATE-REJECT.ECB01.xml":
			if p.Accepted || len(p.Errors) != 1 {
				t.Errorf("want rejected with 1 error, got %+v", p)
			}
		default:
			t.Errorf("unexpected %s", p.FileName)
		}
	}
	again, _ := l.ListAcks(ctx, func(n string) bool { return true })
	if len(again) != 0 {
		t.Errorf("seen acks should not come back")
	}
}

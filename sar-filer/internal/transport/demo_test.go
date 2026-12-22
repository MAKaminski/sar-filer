package transport

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

// The public demo must never reach FinCEN or write outside its folder.
func TestDemoRootLocksTransport(t *testing.T) {
	root := t.TempDir()
	opt := Options{DemoRoot: root}
	for _, mode := range []string{"sftp", "manual_upload"} {
		if _, err := For(model.BankConfig{Transport: model.Transport{Mode: mode, Host: "evil.example"}}, nil, opt); err == nil {
			t.Fatalf("%s allowed in demo", mode)
		}
	}
	for _, dir := range []string{"../../etc", "/etc/passwd", "..", "", "ecb"} {
		tr, err := For(model.BankConfig{Environment: model.EnvProduction, Transport: model.Transport{Mode: "sandbox_local", LocalDir: dir}}, nil, opt)
		if err != nil {
			t.Fatalf("%q: %v", dir, err)
		}
		got := tr.(*Local).Dir
		if !strings.HasPrefix(got, root+string(filepath.Separator)) {
			t.Fatalf("%q escaped the demo root: %s", dir, got)
		}
	}
}

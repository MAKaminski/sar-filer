// Package transport moves one SAR batch file to FinCEN and brings
// acknowledgments back. Three modes:
//
//	sftp          FinCEN SDTM: SFTP on port 10122 with the bank's SSH key
//	manual_upload the officer downloads the file and uploads it on BSA E-Filing;
//	              acknowledgments are uploaded back through POST /v1/filings/:id/ack
//	sandbox_local a simulator for development and tests: files land in a local
//	              folder and an acknowledgment with a fake BSA ID appears next poll
package transport

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
)

// Sent describes where the file went.
type Sent struct {
	Mode string `json:"mode"`
	Ref  string `json:"ref"` // remote path, local path, or "download"
}

// AckFile is one acknowledgment waiting on the server.
type AckFile struct {
	Name string
	Body []byte
}

// Transport is one mode.
type Transport interface {
	Send(ctx context.Context, fileName string, body []byte) (*Sent, error)
	// ListAcks returns acknowledgment files that have not been seen (by name).
	ListAcks(ctx context.Context, seen func(name string) bool) ([]AckFile, error)
}

const SDTMPort = 10122

// Options tune transport selection.
type Options struct {
	// AllowLocalInProduction lets a production bank use the local simulator.
	// Only `sar serve --dev` sets this; a real deployment never does.
	AllowLocalInProduction bool
	// DemoRoot, when set, is the public demo: only the local simulator is
	// allowed, and every bank's simulator folder is forced under DemoRoot, so
	// no one can make the server connect out or write anywhere else.
	DemoRoot string
}

// For returns the transport a bank's config selects.
func For(cfg model.BankConfig, sec secrets.Store, opt Options) (Transport, error) {
	t := cfg.Transport
	if opt.DemoRoot != "" {
		if t.Mode != "sandbox_local" {
			return nil, fmt.Errorf("public demo: reports only go to the built-in FinCEN simulator, never to FinCEN")
		}
		name := filepath.Base(filepath.Clean("/" + t.LocalDir))
		if name == "/" || name == "." || name == ".." {
			name = "bank"
		}
		return &Local{Dir: filepath.Join(opt.DemoRoot, name), Inbox: "inbox", Acks: "acks"}, nil
	}
	switch t.Mode {
	case "sftp":
		return &SFTP{cfg: t, secrets: sec}, nil
	case "manual_upload":
		return Manual{}, nil
	case "sandbox_local":
		if cfg.Environment == model.EnvProduction && !opt.AllowLocalInProduction {
			return nil, fmt.Errorf("sandbox_local transport is not allowed for a production bank")
		}
		if t.LocalDir == "" {
			return nil, fmt.Errorf("sandbox_local needs transport.local_dir")
		}
		return &Local{Dir: t.LocalDir, Inbox: or(t.Folders.Inbox, "inbox"), Acks: or(t.Folders.Acks, "acks")}, nil
	}
	return nil, fmt.Errorf("unknown transport mode %q", t.Mode)
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------- manual upload ----------

// Manual hands the officer the file. Send records nothing remote.
type Manual struct{}

func (Manual) Send(context.Context, string, []byte) (*Sent, error) {
	return &Sent{Mode: "manual_upload", Ref: "download"}, nil
}
func (Manual) ListAcks(context.Context, func(string) bool) ([]AckFile, error) { return nil, nil }

// ---------- SFTP to SDTM ----------

type SFTP struct {
	cfg     model.Transport
	secrets secrets.Store
}

func (s *SFTP) dial(ctx context.Context) (*ssh.Client, *sftp.Client, error) {
	keyBytes, err := s.secrets.Get(s.cfg.SSHKey)
	if err != nil {
		return nil, nil, err
	}
	signer, err := ssh.ParsePrivateKey(keyBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse SSH key %s: %w", s.cfg.SSHKey, err)
	}
	if s.cfg.HostKey == "" {
		return nil, nil, fmt.Errorf("transport.host_key is required: pin FinCEN's SDTM host key")
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.cfg.HostKey))
	if err != nil {
		return nil, nil, fmt.Errorf("parse transport.host_key: %w", err)
	}
	port := s.cfg.Port
	if port == 0 {
		port = SDTMPort
	}
	conf := &ssh.ClientConfig{
		User:            s.cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         20 * time.Second,
	}
	d := net.Dialer{Timeout: conf.Timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.Host, fmt.Sprint(port)))
	if err != nil {
		return nil, nil, fmt.Errorf("dial SDTM: %w", err)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, s.cfg.Host, conf)
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("ssh handshake: %w", err)
	}
	client := ssh.NewClient(c, chans, reqs)
	sc, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return nil, nil, fmt.Errorf("sftp: %w", err)
	}
	return client, sc, nil
}

func (s *SFTP) Send(ctx context.Context, fileName string, body []byte) (*Sent, error) {
	client, sc, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	defer sc.Close()
	remote := path.Join(s.cfg.Folders.Inbox, fileName)
	tmp := remote + ".part"
	f, err := sc.Create(tmp)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", tmp, err)
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	// Rename after the write so SDTM never picks up a partial file.
	if err := sc.PosixRename(tmp, remote); err != nil {
		if err2 := sc.Rename(tmp, remote); err2 != nil {
			return nil, fmt.Errorf("rename %s: %w", tmp, err2)
		}
	}
	return &Sent{Mode: "sftp", Ref: remote}, nil
}

func (s *SFTP) ListAcks(ctx context.Context, seen func(string) bool) ([]AckFile, error) {
	client, sc, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	defer sc.Close()
	entries, err := sc.ReadDir(s.cfg.Folders.Acks)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", s.cfg.Folders.Acks, err)
	}
	var out []AckFile
	for _, e := range entries {
		if e.IsDir() || seen(e.Name()) || !strings.HasSuffix(strings.ToLower(e.Name()), ".xml") {
			continue
		}
		f, err := sc.Open(path.Join(s.cfg.Folders.Acks, e.Name()))
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, AckFile{Name: e.Name(), Body: b})
	}
	return out, nil
}

// ---------- local simulator ----------

// Local simulates SDTM on disk. Send writes <dir>/<inbox>/<file>. ListAcks
// first "processes" every inbox file that has no acknowledgment yet, writing
// one into <dir>/<acks>/ with a fake BSA ID, then returns the unseen acks.
// Every file is accepted unless its name or body contains SIMULATE-REJECT.
type Local struct {
	Dir, Inbox, Acks string
}

func (l *Local) Send(_ context.Context, fileName string, body []byte) (*Sent, error) {
	dir := filepath.Join(l.Dir, l.Inbox)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, fileName)
	if err := os.WriteFile(p, body, 0o644); err != nil {
		return nil, err
	}
	return &Sent{Mode: "sandbox_local", Ref: p}, nil
}

// AckName is the acknowledgment file name for a sent file. FinCEN returns an
// acknowledgment per batch; the simulator and the poller agree on this name.
func AckName(sent string) string { return strings.TrimSuffix(sent, ".xml") + ".ack.xml" }

func (l *Local) ListAcks(_ context.Context, seen func(string) bool) ([]AckFile, error) {
	inbox := filepath.Join(l.Dir, l.Inbox)
	acks := filepath.Join(l.Dir, l.Acks)
	if err := os.MkdirAll(acks, 0o755); err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(inbox)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".xml") {
			continue
		}
		ackPath := filepath.Join(acks, AckName(e.Name()))
		if _, err := os.Stat(ackPath); err == nil {
			continue
		}
		body, err := os.ReadFile(filepath.Join(inbox, e.Name()))
		if err != nil {
			return nil, err
		}
		ack := SimulateAck(e.Name(), body)
		if err := os.WriteFile(ackPath, ack, 0o644); err != nil {
			return nil, err
		}
	}
	var out []AckFile
	ackEntries, _ := os.ReadDir(acks)
	for _, e := range ackEntries {
		if e.IsDir() || seen(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(acks, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, AckFile{Name: e.Name(), Body: b})
	}
	return out, nil
}

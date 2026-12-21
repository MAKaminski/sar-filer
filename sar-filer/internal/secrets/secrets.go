// Package secrets resolves secret://<bank>/<name> references. The config file
// never holds a secret, only a reference. Two stores ship: process environment
// (SAR_SECRET_<BANK>_<NAME>) and a directory of files. A bank's own vault
// (HashiCorp Vault, AWS Secrets Manager, ...) plugs in behind the same
// interface.
package secrets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store resolves one reference to its bytes.
type Store interface {
	Get(ref string) ([]byte, error)
}

// Parse splits secret://bank/name.
func Parse(ref string) (bank, name string, err error) {
	if !strings.HasPrefix(ref, "secret://") {
		return "", "", fmt.Errorf("not a secret reference: %q", ref)
	}
	parts := strings.SplitN(strings.TrimPrefix(ref, "secret://"), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("want secret://<bank>/<name>, got %q", ref)
	}
	return parts[0], parts[1], nil
}

// Env reads from the process environment: SAR_SECRET_<BANK>_<NAME>.
type Env struct{}

// EnvKey is the variable name for a reference (upper case, non-alphanumerics to _).
func EnvKey(bank, name string) string {
	clean := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToUpper(s) {
			if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	return "SAR_SECRET_" + clean(bank) + "_" + clean(name)
}

func (Env) Get(ref string) ([]byte, error) {
	bank, name, err := Parse(ref)
	if err != nil {
		return nil, err
	}
	v, ok := os.LookupEnv(EnvKey(bank, name))
	if !ok {
		return nil, fmt.Errorf("secret %s is not set (variable %s)", ref, EnvKey(bank, name))
	}
	return []byte(v), nil
}

// Dir reads <root>/<bank>/<name>.
type Dir struct{ Root string }

func (d Dir) Get(ref string) ([]byte, error) {
	bank, name, err := Parse(ref)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(d.Root, bank, name))
	if err != nil {
		return nil, fmt.Errorf("secret %s: %w", ref, err)
	}
	return b, nil
}

// Chain tries each store in order.
type Chain []Store

func (c Chain) Get(ref string) ([]byte, error) {
	var errs []error
	for _, s := range c {
		b, err := s.Get(ref)
		if err == nil {
			return b, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

// Default is the environment first, then a directory named by SAR_SECRETS_DIR.
func Default() Store {
	c := Chain{Env{}}
	if d := os.Getenv("SAR_SECRETS_DIR"); d != "" {
		c = append(c, Dir{Root: d})
	}
	return c
}

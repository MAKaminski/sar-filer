package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

// Auth resolves who is calling.
//
// Development: POST /v1/session with a work email signs the user in if the
// local part is in some bank's roles; the cookie is HMAC-signed. With --dev
// an X-User header is also accepted so the CLI and tests can act as anyone.
// Agents: Authorization: Bearer <SAR_AGENT_TOKEN> plus X-Agent: <name>.
// Production: put an OIDC proxy in front and map its identity header here;
// roles still come from the bank's config (directory groups).
type Auth struct {
	Key        []byte
	Dev        bool
	AgentToken string
}

func NewAuth(dev bool) *Auth {
	a := &Auth{Dev: dev, AgentToken: os.Getenv("SAR_AGENT_TOKEN")}
	if k := os.Getenv("SAR_SESSION_KEY"); k != "" {
		a.Key = []byte(k)
	} else {
		a.Key = make([]byte, 32)
		rand.Read(a.Key)
	}
	return a
}

const cookieName = "sar_session"

func (a *Auth) sign(payload string) string {
	m := hmac.New(sha256.New, a.Key)
	m.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) verify(token string) (string, bool) {
	i := strings.LastIndex(token, ".")
	if i < 0 {
		return "", false
	}
	payload, sig := token[:i], token[i+1:]
	m := hmac.New(sha256.New, a.Key)
	m.Write([]byte(payload))
	if !hmac.Equal([]byte(hex.EncodeToString(m.Sum(nil))), []byte(sig)) {
		return "", false
	}
	return payload, true
}

// SetSession writes the cookie: user|bank|expiry.
func (a *Auth) SetSession(w http.ResponseWriter, user, bankID string, secure bool) {
	exp := time.Now().Add(12 * time.Hour).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", user, bankID, exp)))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: a.sign(payload), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: 12 * 3600})
}

func (a *Auth) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
}

// Identity is the resolved caller before roles are attached.
type Identity struct {
	User   string // a.rivera (no prefix) or agent name
	Agent  bool
	BankID string // from the session, may be empty
}

var errUnauthenticated = errors.New("not signed in")

func (a *Auth) Identify(r *http.Request) (Identity, error) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimPrefix(h, "Bearer ")
		if a.AgentToken != "" && hmac.Equal([]byte(tok), []byte(a.AgentToken)) {
			name := r.Header.Get("X-Agent")
			if name == "" {
				return Identity{}, errors.New("X-Agent header is required with an agent token")
			}
			return Identity{User: name, Agent: true, BankID: r.Header.Get("X-Bank")}, nil
		}
		if a.Dev && strings.HasPrefix(tok, "dev:") {
			return Identity{User: strings.TrimPrefix(tok, "dev:"), BankID: r.Header.Get("X-Bank")}, nil
		}
		return Identity{}, errors.New("bad bearer token")
	}
	if a.Dev {
		if u := r.Header.Get("X-User"); u != "" {
			if strings.HasPrefix(u, "agent:") {
				return Identity{User: strings.TrimPrefix(u, "agent:"), Agent: true, BankID: r.Header.Get("X-Bank")}, nil
			}
			return Identity{User: strings.TrimPrefix(u, "user:"), BankID: r.Header.Get("X-Bank")}, nil
		}
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return Identity{}, errUnauthenticated
	}
	payload, ok := a.verify(c.Value)
	if !ok {
		return Identity{}, errUnauthenticated
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Identity{}, errUnauthenticated
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return Identity{}, errUnauthenticated
	}
	var exp int64
	fmt.Sscan(parts[2], &exp)
	if time.Now().Unix() > exp {
		return Identity{}, errUnauthenticated
	}
	return Identity{User: parts[0], BankID: parts[1]}, nil
}

// RolesOf returns the roles a user holds at a bank, from the wizard's step 3.
func RolesOf(b *model.Bank, user string) []string {
	var roles []string
	has := func(list []string) bool {
		for _, u := range list {
			if strings.EqualFold(u, user) {
				return true
			}
		}
		return false
	}
	if has(b.Config.Roles.Analysts) {
		roles = append(roles, "analyst")
	}
	if has(b.Config.Roles.Officers) || has(b.Config.Approval.Approvers) {
		roles = append(roles, "officer")
	}
	if has(b.Config.Roles.Admins) {
		roles = append(roles, "admin")
	}
	return roles
}

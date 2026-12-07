package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

const audSession = "session"

// SessionTTL is how long a sign-in lasts.
const SessionTTL = 30 * 24 * time.Hour

// SessionCookieName names the browser session cookie. Over HTTPS it has the
// __Host- prefix: browsers then accept it only when it is Secure, host-only,
// and Path=/, so a sibling subdomain can neither set nor shadow it. Plain
// HTTP is for local development only and keeps the bare name.
func SessionCookieName(secure bool) string {
	if secure {
		return "__Host-slashdocs_session"
	}
	return "slashdocs_session"
}

// SecureOrigin reports whether the public app origin uses HTTPS, and thus
// whether its cookies are Secure.
func SecureOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Scheme, "https")
}

type SessionCodec struct{ Secret []byte }

type signedPayload struct {
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	ExpiresAt int64  `json:"exp"`
}

func (s SessionCodec) Sign(userID string) string {
	return s.SignForAudience(userID, audSession, SessionTTL)
}

func (s SessionCodec) SignForAudience(userID, audience string, ttl time.Duration) string {
	p := signedPayload{Subject: userID, Audience: audience, ExpiresAt: time.Now().Add(ttl).Unix()}
	payload, _ := json.Marshal(p)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte(payloadB64))
	sig := mac.Sum(nil)
	return "v1." + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig)
}
func (s SessionCodec) VerifySession(v string) (string, bool) {
	return s.VerifyAudience(v, audSession)
}

func (s SessionCodec) VerifyAudience(v, audience string) (string, bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return "", false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte(parts[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	var p signedPayload
	if err := json.Unmarshal(payload, &p); err != nil || p.Subject == "" || p.Audience != audience || p.ExpiresAt < time.Now().Unix() {
		return "", false
	}
	return p.Subject, true
}

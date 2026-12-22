package auth

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
)

type PrincipalType string

const (
	PrincipalUser           PrincipalType = "user"
	PrincipalServiceAccount PrincipalType = "service_account"
	PrincipalGoogleGroup    PrincipalType = "google_group"
	// PrincipalAnyone represents "everyone who can authenticate to this
	// server". On an org deployment the login gate scopes that set to the
	// org's members. It is stored as a grant with an empty principal id.
	PrincipalAnyone PrincipalType = "anyone"
	// PrincipalAnonymous represents an unauthenticated caller. A public
	// deployment gives it to a caller without credentials on the routes that
	// read a document, where only "anyone" grants apply to it.
	PrincipalAnonymous PrincipalType = "anonymous"
)

// ActorVia identifies the transport through which an agent acted. An empty
// value means a person acted directly in the web UI.
type ActorVia string

const (
	ViaWeb            ActorVia = ""
	ViaCLI            ActorVia = "cli"
	ViaMCP            ActorVia = "mcp"
	ViaServiceAccount ActorVia = "service_account"
)

const maxAgentNameRunes = 64

// AgentNameHeader is an optional request header allowing CLI or MCP clients to
// announce their display name (e.g. "Claude Code"). Ignored on web cookie auth.
const AgentNameHeader = "X-Slashdocs-Agent-Name"

type Principal struct {
	Type       PrincipalType `json:"type"`
	ID         string        `json:"id"`
	Email      string        `json:"email,omitempty"`
	Name       string        `json:"name,omitempty"`
	PictureURL string        `json:"picture_url,omitempty"`
	// Agent is true when the action was performed by an agent (via MCP, CLI,
	// or a service account) rather than directly by a person in the web UI.
	Agent bool `json:"agent,omitempty"`
	// Via names the agent transport ("mcp", "cli", or "service_account").
	// Empty for direct human actions in the web UI.
	Via ActorVia `json:"via,omitempty"`
	// AgentName optionally names the agent client (e.g. "Claude Code") acting
	// on behalf of the principal.
	AgentName string `json:"agent_name,omitempty"`

	// GoogleGroupIDs and GoogleGroupMembershipState are authorization inputs,
	// not principal profile data. Excluding them from JSON prevents a
	// user's group graph (and resolution failures) from leaking through API
	// responses that serialize the authenticated principal.
	GoogleGroupIDs             []string `json:"-"`
	GoogleGroupMembershipState string   `json:"-"`
}

// IsAgent reports whether p represents an agent action (MCP, CLI, or a service
// account) rather than a person acting directly in the web UI.
func (p Principal) IsAgent() bool {
	return p.Agent || p.Type == PrincipalServiceAccount || p.Via == ViaCLI || p.Via == ViaMCP || p.Via == ViaServiceAccount
}

// EffectiveVia returns the normalized ActorVia value for storage and display.
func (p Principal) EffectiveVia() ActorVia {
	switch p.Via {
	case ViaCLI, ViaMCP, ViaServiceAccount:
		return p.Via
	default:
		if p.Type == PrincipalServiceAccount {
			return ViaServiceAccount
		}
		return ViaWeb
	}
}

// WithActor returns a copy of p with consistent Agent, Via, and sanitized
// AgentName fields.
func (p Principal) WithActor(via ActorVia, agentName string) Principal {
	p.Via = via
	if via == ViaWeb && p.Type == PrincipalServiceAccount {
		p.Via = ViaServiceAccount
	}
	p.Agent = p.Type == PrincipalServiceAccount || p.Via == ViaCLI || p.Via == ViaMCP || p.Via == ViaServiceAccount
	if p.Agent {
		p.AgentName = SanitizeAgentName(agentName)
	} else {
		p.AgentName = ""
	}
	return p
}

// NormalizeActor ensures Agent and Via are consistent on p.
func (p Principal) NormalizeActor() Principal {
	return p.WithActor(p.EffectiveVia(), p.AgentName)
}

// SameActor reports whether a and b represent the same identity acting in the
// same capacity (human vs agent). A person in the web UI and their own MCP/CLI
// agent share a Principal (Type+ID) for authorization, but are distinct actors.
func SameActor(a, b Principal) bool {
	return a.Type == b.Type && a.ID == b.ID && a.IsAgent() == b.IsAgent()
}

// SanitizeAgentName strips control and Unicode format characters (including
// BiDi overrides and zero-width characters), collapses whitespace, and bounds
// an agent client name so it is safe to store and display in UI labels.
func SanitizeAgentName(raw string) string {
	valid := strings.ToValidUTF8(raw, "")
	var b strings.Builder
	b.Grow(len(valid))
	inSpace := false
	for _, r := range valid {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() > 0 && !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	runes := []rune(cleaned)
	if len(runes) > maxAgentNameRunes {
		return strings.TrimSpace(string(runes[:maxAgentNameRunes]))
	}
	return cleaned
}

const (
	GoogleGroupMembershipResolved    = "resolved"
	GoogleGroupMembershipUnavailable = "unavailable"
)

type Authenticator interface {
	Authenticate(r *http.Request) (*Principal, error)
}

var ErrUnauthorized = errors.New("unauthorized")

// ErrNotFound is the canonical "principal/record not found" sentinel. The repo
// layer's repo.ErrNotFound wraps this so that lower-level packages (e.g. this
// auth package, which must not import repo to avoid an import cycle) can still
// detect not-found results via errors.Is.
var ErrNotFound = errors.New("not found")

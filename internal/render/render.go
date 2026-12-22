// Package render wraps untrusted document HTML in the page that hosts it for
// the slashdocs app: a sandboxed iframe and the bridge that connects the
// document to comments, the theme, and document KV. The server and
// `slashdocs local` use it.
package render

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"strings"
)

// bridgeFS embeds a tracked placeholder so plain Go builds remain valid before
// the frontend toolchain generates bridge_dist/bridge.js.
//
//go:embed all:bridge_dist
var bridgeFS embed.FS

func readEmbeddedBridgeAsset(name string) string {
	source, err := bridgeFS.ReadFile("bridge_dist/" + name)
	if err != nil {
		return ""
	}
	return string(source)
}

var (
	bridgeJSSource         = readEmbeddedBridgeAsset("bridge.js")
	bridgeSourceHash       = strings.TrimSpace(readEmbeddedBridgeAsset("bridge.source.sha256"))
	bridgeBundleHash       = strings.TrimSpace(readEmbeddedBridgeAsset("bridge.sha256"))
	errMissingBridgeBundle = errors.New("sandbox bridge bundle is missing; run `make frontend` before building the server")
	errMissingBridgeHash   = errors.New("sandbox bridge integrity metadata is missing or invalid; run `make frontend` before building the server")
	errUnlinkedBridgeBuild = errors.New("sandbox bridge source fingerprint is missing from the binary; build the server with `make backend`")
	errStaleBridgeBundle   = errors.New("sandbox bridge bundle is stale; run `make frontend` and rebuild the server")
	errCorruptBridgeBundle = errors.New("sandbox bridge bundle failed its integrity check; run `make frontend` and rebuild the server")
)

// ValidateBridge rejects an embedded bridge that is absent, stale, or
// corrupt. sourceHash is the fingerprint of every TypeScript source under
// frontend/bridge/ at build time, so a change to any bridge module
// invalidates an outdated bundle.
func ValidateBridge(sourceHash string) error {
	return validateEmbeddedBridgeSource(bridgeJSSource, bridgeSourceHash, bridgeBundleHash, sourceHash)
}

func validateEmbeddedBridgeSource(source, generatedSourceHash, generatedBundleHash, expectedSourceHash string) error {
	if strings.TrimSpace(source) == "" {
		return errMissingBridgeBundle
	}
	if !validSHA256(generatedSourceHash) || !validSHA256(generatedBundleHash) {
		return errMissingBridgeHash
	}
	if !validSHA256(expectedSourceHash) {
		return errUnlinkedBridgeBuild
	}
	if !strings.EqualFold(generatedSourceHash, expectedSourceHash) {
		return fmt.Errorf("%w: generated from %s, building from %s", errStaleBridgeBundle, generatedSourceHash, expectedSourceHash)
	}
	sum := sha256.Sum256([]byte(source))
	if !strings.EqualFold(generatedBundleHash, hex.EncodeToString(sum[:])) {
		return errCorruptBridgeBundle
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// wrapperTmpl renders the sandboxed iframe that hosts untrusted user HTML.
// Using html/template ensures the srcdoc attribute value is correctly escaped
// (including </script> sequences inside inline scripts).
var wrapperTmpl = template.Must(template.New("wrapper").Parse(`<!doctype html><html><head><meta charset="utf-8"><title>slashdocs render</title><style>html,body{margin:0;height:100%;overflow:hidden}#slashdocs-doc{border:0;width:100%;height:100vh}</style><script>try{var u=new URL(location.href),t=u.searchParams.get("slashdocs_theme");window.__slashdocsTheme=t==="dark"||t==="light"?t:null;if(u.searchParams.has("token")){u.searchParams.delete("token");history.replaceState(null,"",u.pathname+(u.search||"")+u.hash)}}catch(e){}</script></head><body><iframe id="slashdocs-doc" sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox" srcdoc="{{.SrcDoc}}"></iframe><script>window.__SLASHDOCS_APP_ORIGIN__={{.AppOriginJS}};{{.BridgeJS}}</script></body></html>`))

type wrapperData struct {
	// SrcDoc is the user HTML with source positions and the bridge
	// prelude. html/template escapes it for the
	// double-quoted srcdoc attribute context (including </script> inside
	// inline scripts), so no manual escaping is needed.
	SrcDoc      string
	AppOriginJS template.JS
	BridgeJS    template.JS
}

// bridgePrelude queues document API calls until the bridge loads. Documents
// written before the rename call window.aidocs, so it is an alias. It also
// stamps the reader's theme on the document before the document's own scripts
// run, so theme-aware documents paint correctly on the first frame and a
// document that reloads itself on a theme change comes back already themed.
const bridgePrelude = `<script id="slashdocs-bootstrap">(function(){try{var th=window.parent&&window.parent.__slashdocsTheme;if(th==="dark"||th==="light"){document.documentElement.setAttribute("data-slashdocs-theme",th);document.documentElement.setAttribute("data-aidocs-theme",th);}}catch(e){}if(window.slashdocs&&window.slashdocs.kv&&window.slashdocs.github&&window.slashdocs.github.connect)return;var q=[],gq=[],handlers={kvchange:[]};function enqueue(op,args){return new Promise(function(resolve,reject){q.push({op:op,args:Array.prototype.slice.call(args),resolve:resolve,reject:reject});});}function github(input){return new Promise(function(resolve,reject){gq.push({input:input,resolve:resolve,reject:reject});});}function githubConnect(){window.__slashdocsGitHubConnectQueued=true;}function off(event,handler){if(event!=="kvchange")return;handlers.kvchange=handlers.kvchange.filter(function(h){return h!==handler;});}function on(event,handler){if(event==="kvchange"&&typeof handler==="function"){handlers.kvchange.push(handler);return function(){off(event,handler);};}}window.__slashdocsKVQueue=q;window.__slashdocsGitHubQueue=gq;window.__slashdocsKVHandlers=handlers;window.slashdocs=window.aidocs=Object.assign(window.slashdocs||{},{kv:{get:function(){return enqueue("get",arguments);},all:function(){return enqueue("all",arguments);},meta:function(){return enqueue("meta",arguments);},set:function(){return enqueue("set",arguments);},delete:function(){return enqueue("delete",arguments);},patch:function(){return enqueue("patch",arguments);},undo:function(){return enqueue("undo",arguments);},redo:function(){return enqueue("redo",arguments);}},me:function(){return enqueue("me",arguments);},github:{getRawContent:github,connect:githubConnect},on:on,off:off});})();</script>`

func userHTMLWithBridgePrelude(userHTML []byte) string {
	s := string(userHTML)
	lower := strings.ToLower(s)
	for _, tag := range []string{"head", "html"} {
		if end := findStartTagEnd(lower, tag); end >= 0 {
			return s[:end+1] + bridgePrelude + s[end+1:]
		}
	}
	if idx := strings.Index(lower, "<!doctype"); idx >= 0 {
		if end := strings.IndexByte(lower[idx:], '>'); end >= 0 {
			insertAt := idx + end + 1
			return s[:insertAt] + bridgePrelude + s[insertAt:]
		}
	}
	return bridgePrelude + s
}

func findStartTagEnd(lowerHTML, tag string) int {
	needle := "<" + tag
	for offset := 0; offset < len(lowerHTML); {
		idx := strings.Index(lowerHTML[offset:], needle)
		if idx < 0 {
			return -1
		}
		idx += offset
		next := idx + len(needle)
		if next < len(lowerHTML) {
			switch lowerHTML[next] {
			case '>', '/', ' ', '\t', '\n', '\r', '\f':
			default:
				offset = next
				continue
			}
		}
		end := strings.IndexByte(lowerHTML[next:], '>')
		if end < 0 {
			return -1
		}
		return next + end
	}
	return -1
}

func appOriginScriptValue(appOrigin string) template.JS {
	originJSON, err := json.Marshal(appOrigin)
	if err != nil {
		panic(err) // encoding a string as JSON cannot fail
	}
	//nolint:gosec // G203: json.Marshal produces a quoted JS string literal with script-breaking characters escaped.
	return template.JS(originJSON)
}

func embeddedBridgeScript() template.JS {
	//nolint:gosec // G203: bridgeJSSource is a build-time embedded repository asset, never user-controlled input.
	return template.JS(bridgeJSSource)
}

// Wrap returns the full wrapper page that embeds userHTML inside a sandboxed
// iframe. The bridge sends its messages only to appOrigin. The start tags of
// userHTML carry their source positions, which the prelude does not shift.
func Wrap(userHTML []byte, appOrigin string) []byte {
	data := wrapperData{
		SrcDoc:      userHTMLWithBridgePrelude(tagSource(userHTML)),
		AppOriginJS: appOriginScriptValue(appOrigin),
		BridgeJS:    embeddedBridgeScript(),
	}
	var sb strings.Builder
	if err := wrapperTmpl.Execute(&sb, data); err != nil {
		// Fallback: should never happen with a valid template.
		return []byte("<!doctype html><html><body>render error</body></html>")
	}
	return []byte(sb.String())
}

// CSP is the Content-Security-Policy of a wrapper page. Documents can load
// any resource, but only appOrigin can frame them.
func CSP(appOrigin string) string {
	return "default-src 'none'; img-src * data: blob:; media-src * data: blob:; font-src * data: blob:; style-src * 'unsafe-inline'; script-src * 'unsafe-inline' 'unsafe-eval'; connect-src *; frame-src *; worker-src * blob:; object-src 'none'; frame-ancestors " + appOrigin
}

// AllowedHostsCSP is the Content-Security-Policy of a wrapper page when the
// deployment limits documents to allowedHosts. Documents can still use inline
// scripts and styles and data: and blob: URLs, and can load from and connect
// to the render origin itself and https://<host> for each allowed host, but
// nowhere else: a document, or a script it loads, cannot send its contents to
// an arbitrary host by fetch, image, frame or form. With no allowed hosts it
// returns CSP(appOrigin), so the setting is opt-in.
func AllowedHostsCSP(appOrigin string, allowedHosts []string) string {
	if len(allowedHosts) == 0 {
		return CSP(appOrigin)
	}
	return "default-src 'none'; " + allowedHostsDirectives(allowedHosts) + "; frame-ancestors " + appOrigin
}

// PrintCSP is the Content-Security-Policy of the print view, which nothing
// may frame. With allowed hosts it applies the same limits as
// AllowedHostsCSP.
func PrintCSP(allowedHosts []string) string {
	if len(allowedHosts) == 0 {
		return "default-src 'none'; img-src * data: blob:; media-src * data: blob:; font-src * data: blob:; style-src * 'unsafe-inline'; script-src 'unsafe-inline'; connect-src *; frame-ancestors 'none'; object-src 'none'"
	}
	return "default-src 'none'; " + allowedHostsDirectives(allowedHosts) + "; frame-ancestors 'none'"
}

func allowedHostsDirectives(allowedHosts []string) string {
	sources := make([]string, 0, len(allowedHosts)+1)
	sources = append(sources, "'self'")
	for _, h := range allowedHosts {
		sources = append(sources, "https://"+h)
	}
	src := strings.Join(sources, " ")
	return strings.Join([]string{
		"img-src " + src + " data: blob:",
		"media-src " + src + " data: blob:",
		"font-src " + src + " data:",
		"style-src " + src + " 'unsafe-inline'",
		"script-src " + src + " 'unsafe-inline' 'unsafe-eval'",
		"connect-src " + src,
		"frame-src " + src,
		"worker-src " + src + " blob:",
		"form-action 'none'",
		"object-src 'none'",
	}, "; ")
}

// ErrInvalidAllowedHost reports an entry of SLASHDOCS_RENDER_ALLOWED_HOSTS
// that is not a plain hostname.
var ErrInvalidAllowedHost = errors.New("invalid allowed host")

// ParseAllowedHosts checks hostnames for AllowedHostsCSP. Each entry is a
// lowercase hostname such as fonts.googleapis.com, optionally with a leading
// "*." wildcard for its subdomains. Schemes, paths, ports and anything that
// could change the policy are rejected.
func ParseAllowedHosts(hosts []string) ([]string, error) {
	out := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h == "" {
			continue
		}
		name := strings.TrimPrefix(h, "*.")
		if !validHostname(name) {
			return nil, fmt.Errorf("%w %q: use a hostname such as fonts.googleapis.com or *.example.com", ErrInvalidAllowedHost, raw)
		}
		out = append(out, h)
	}
	return out, nil
}

func validHostname(name string) bool {
	if name == "" || len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

package render

import (
	"crypto/sha256"
	"encoding/base64"
)

// expiredScript tells the app that framed the page that its render URL does
// not open, as after its token expired. The message holds no data, so any
// parent may read it.
const expiredScript = `parent.postMessage({type:"slashdocs:render-expired"},"*")`

// Expired is the page of a render URL whose token is not valid. A browser
// can load a frame again by itself, as after it stopped the frame of a
// hidden tab, and the token in its URL lives only minutes. The app then
// gets a new URL, and the reader sees no error.
var Expired = []byte("<!doctype html><script>" + expiredScript + "</script>")

var expiredScriptHash = sha256.Sum256([]byte(expiredScript))

// ExpiredCSP is the Content-Security-Policy of Expired: only its own script
// runs, and only appOrigin can frame it.
func ExpiredCSP(appOrigin string) string {
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(expiredScriptHash[:]) + "'; frame-ancestors " + appOrigin
}

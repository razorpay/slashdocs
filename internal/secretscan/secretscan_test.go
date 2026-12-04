package secretscan

import (
	"reflect"
	"strings"
	"testing"
)

// Test values are built from parts, so that this file itself does not look
// like it holds secrets.
var (
	awsKey    = "AKIA" + "IOSFODNN7EXAMPLE"
	githubPAT = "ghp_" + strings.Repeat("a1B2", 9)
	slackBot  = "xoxb-" + "1234567890-abcdefghij"
	pemHeader = "-----BEGIN " + "RSA PRIVATE KEY-----"
	rzpLive   = "rzp_live_" + "AbCdEfGh123456"
)

func TestScanFindsEachKindWithItsLine(t *testing.T) {
	doc := "<p>intro</p>\n<pre>" + awsKey + "</pre>\n<p>ok</p>\n" + pemHeader + "\n<code>" + githubPAT + " " + slackBot + "</code>\n" + rzpLive
	got := Scan(nil, []byte(doc))
	want := []Finding{
		{"AWS access key", 2},
		{"private key", 4},
		{"GitHub token", 5},
		{"Slack token", 5},
		{"Razorpay live key", 6},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan = %+v, want %+v", got, want)
	}
}

func TestScanIgnoresNearMisses(t *testing.T) {
	for _, doc := range []string{
		"Set AWS_ACCESS_KEY_ID to your key, for example AKIA followed by 16 characters.",
		"rzp_test_" + "AbCdEfGh123456", // test-mode keys are not secret
		"ghp_short",
		"-----BEGIN PUBLIC KEY-----",
		"<img src=\"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==\">",
	} {
		if got := Scan(nil, []byte(doc)); len(got) != 0 {
			t.Errorf("Scan(%q) = %+v, want nothing", doc, got)
		}
	}
}

func TestScanReportsOnlySecretsThatTheBaseDoesNotHave(t *testing.T) {
	base := []byte("<p>" + awsKey + "</p>")
	doc := []byte("<p>" + awsKey + "</p>\n<p>" + rzpLive + "</p>")
	want := []Finding{{"Razorpay live key", 2}}
	if got := Scan(base, doc); !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan = %+v, want %+v", got, want)
	}
}

func TestDescribeNeverShowsTheSecret(t *testing.T) {
	findings := Scan(nil, []byte(awsKey+"\n"+pemHeader))
	got := Describe(findings)
	if got != "AWS access key on line 1, private key on line 2" {
		t.Fatalf("Describe = %q", got)
	}
	if strings.Contains(got, awsKey) {
		t.Fatal("Describe shows the secret")
	}
}

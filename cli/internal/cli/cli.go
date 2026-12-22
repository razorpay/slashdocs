package cli

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type globals struct {
	server, token, agentName    string
	json, quiet, verbose, local bool
}

// usageError marks an error as a CLI usage problem (bad flags/args) so ExitCode
// can map it to exit code 2 without fragile string matching.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// errSADisabled is returned when service-account commands are turned off.
var errSADisabled = errors.New("service account commands are disabled by SLASHDOCS_DISABLE_SA_COMMANDS")

func Execute(args []string) (string, error) {
	var out bytes.Buffer
	err := Run(&out, args)
	return out.String(), err
}

// Run runs the CLI with args and writes command output to out. With --json, a
// failure also writes its error envelope to out, so out holds one JSON value.
func Run(out io.Writer, args []string) error {
	g := &globals{}
	root := newRoot(g, out)
	root.SetArgs(args)
	err := root.Execute()
	if err != nil && g.json && !errors.As(err, new(reportedError)) {
		_ = renderValue(out, g, errorEnvelope(err))
	}
	return err
}

func newRoot(g *globals, out io.Writer) *cobra.Command {
	root := &cobra.Command{Use: "slashdocs", Short: "CLI for slashdocs HTML document review", Long: "CLI for slashdocs HTML document review.\n\nAgents: before authoring or publishing a slashdocs document, run `slashdocs guidelines` and follow that output.\n\nDefault output is compact, agent-friendly key=value text. Use --json for machine-readable JSON: stdout then holds exactly one JSON value, which is {\"ok\": true} when the server returns no body, and {\"error\": {\"code\", \"message\", \"details\"}} when the command fails.\n\nTo try slashdocs without a server or login, add --local to a command: `slashdocs --local docs create report.html`. It uses slashdocs local on this computer, and starts it the first time. slashdocs local keeps documents and comments in a folder on this computer. Sharing, version history, full-text search, labels, and notifications need a slashdocs server.", SilenceUsage: true, SilenceErrors: true}
	// Each command runs the hooks of all its parents, so --local applies to
	// commands that have their own hooks, such as `sa`.
	cobra.EnableTraverseRunHooks = true
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		// cobra checks required flags and flag groups after this hook, and
		// does not mark the errors as usage errors, so check them first.
		if err := errors.Join(cmd.ValidateRequiredFlags(), cmd.ValidateFlagGroups()); err != nil {
			return usageError{err}
		}
		if !g.local || strings.HasPrefix(cmd.CommandPath(), "slashdocs local") || cmd.CommandPath() == "slashdocs docs watch" {
			return nil
		}
		return useLocal(g)
	}
	root.PersistentPostRun = func(cmd *cobra.Command, args []string) {
		switch cmd.CommandPath() {
		case "slashdocs update", "slashdocs skills update", "slashdocs version", "slashdocs guidelines", "slashdocs docs watch", "slashdocs docs wait":
			return
		}
		if strings.HasPrefix(cmd.CommandPath(), "slashdocs local") || g.local {
			return
		}
		c, err := client(g)
		if err != nil {
			return
		}
		maybeNudgeUpdate(g, c)
	}
	root.SetOut(out)
	root.SetErr(os.Stderr)
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageError{fmt.Errorf("%w\n\n%s", err, helpHint(cmd))}
	})
	root.PersistentFlags().StringVar(&g.server, "server", "", "API server URL")
	root.PersistentFlags().StringVar(&g.token, "token", "", "Bearer token")
	root.PersistentFlags().StringVar(&g.agentName, "agent-name", "", "Optional agent client name (e.g. \"Claude Code\", or SLASHDOCS_AGENT_NAME)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "JSON output")
	root.PersistentFlags().BoolVarP(&g.quiet, "quiet", "q", false, "quiet")
	root.PersistentFlags().BoolVarP(&g.verbose, "verbose", "v", false, "verbose")
	root.PersistentFlags().BoolVar(&g.local, "local", false, "use slashdocs local on this computer, and start it if it is not running")
	root.AddCommand(notificationsCmd(g, out, false), authCmd(g, out), contextCmd(g, out), docsCmd(g, out), foldersCmd(g, out), saRoot(g, out), openCmd(g, out), guidelinesCmd(g, out), configCmd(g, out), versionCmd(g, out), updateCmd(g, out), skillsCmd(g, out), localCmd(g, out))
	checkArgs(root)
	return root
}

// checkArgs makes cmd and its subcommands reject positional arguments that
// they do not take, with a usageError that names the problem. A command
// without Args takes none. A command group prints its help, and rejects an
// unknown subcommand: cobra validates Args only on runnable commands, so the
// group gets a RunE.
func checkArgs(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		checkArgs(sub)
	}
	if cmd.HasSubCommands() && !cmd.Runnable() {
		cmd.Args = unknownSubcommand
		// The default of cobra, which SuggestionsFor does not apply.
		cmd.SuggestionsMinimumDistance = 2
		cmd.RunE = func(*cobra.Command, []string) error { return pflag.ErrHelp }
		return
	}
	validate := cmd.Args
	if validate == nil {
		validate = cobra.NoArgs
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return usageError{argsError(cmd, args, err)}
		}
		return nil
	}
}

// unknownSubcommand is the Args of a command group. Without arguments, it asks
// cobra for the help, as cobra does for a group that is not runnable. Args
// runs before the run hooks, so the help never starts slashdocs local or
// calls the server.
func unknownSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return pflag.ErrHelp
	}
	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
	if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "\n\nDid you mean this?\n\t" + strings.Join(s, "\n\t")
	}
	return usageError{fmt.Errorf("%s\n\n%s", msg, helpHint(cmd))}
}

func helpHint(cmd *cobra.Command) string {
	return fmt.Sprintf("Run '%s --help' for usage.", cmd.CommandPath())
}

// argsError names the missing or extra argument when it can, and adds the
// usage line, the examples, and a pointer to the help.
func argsError(cmd *cobra.Command, args []string, err error) error {
	want := strings.Fields(cmd.Use)[1:]
	problem := err.Error()
	switch {
	case len(args) < len(want) && strings.HasPrefix(want[len(args)], "<"):
		problem = "missing argument " + want[len(args)]
	case len(args) > len(want):
		problem = fmt.Sprintf("unexpected argument %q", args[len(want)])
	}
	usage := "Usage: " + cmd.UseLine()
	if cmd.Example != "" {
		usage += "\nExamples:\n" + cmd.Example
	}
	return fmt.Errorf("%s\n\n%s\n\n%s", problem, usage, helpHint(cmd))
}

// run is the shared command body: build a client, perform the call, then render
// the response through the single output path.
func run(g *globals, out io.Writer, fn func(*Client) ([]byte, error)) error {
	c, err := client(g)
	if err != nil {
		return err
	}
	b, err := fn(c)
	if err != nil {
		return err
	}
	return render(out, g, b)
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return 3
		case http.StatusNotFound:
			return 4
		case http.StatusConflict:
			return 5
		}
		return 1
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return 6
	}
	var uerr usageError
	if errors.As(err, &uerr) {
		return 2
	}
	if errors.Is(err, errSADisabled) {
		return 2
	}
	return 1
}

// simple builds a GET/DELETE-style command that takes a fixed arg count and
// posts no body.
func simple(g *globals, out io.Writer, use, method, path string, n int) *cobra.Command {
	return &cobra.Command{Use: use, Short: shortFor(use), Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
		return run(g, out, func(c *Client) ([]byte, error) {
			return c.do(method, path, nil, "")
		})
	}}
}

// simplePath builds a single-id command whose path template has one %s. use
// names the id, such as "show <doc_id>".
func simplePath(g *globals, out io.Writer, use, method, tmpl string) *cobra.Command {
	return &cobra.Command{Use: use, Short: shortFor(strings.Fields(use)[0]), Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return run(g, out, func(c *Client) ([]byte, error) {
			return c.do(method, apiPath(tmpl, args[0]), nil, "")
		})
	}}
}

// mutate builds a bodyless mutating command (DELETE/POST) that reports the
// action conversationally instead of echoing the API payload. The path
// template's %s segments are filled from the positional args, and msg builds
// the confirmation line from those same args.
func mutate(g *globals, out io.Writer, use, short, method, tmpl string, n int, msg func(args []string) string) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
		return action(g, out, func(c *Client) ([]byte, error) {
			return c.do(method, apiPath(tmpl, args...), nil, "")
		}, func(map[string]any) string { return msg(args) })
	}}
}

func shortFor(use string) string {
	switch use {
	case "list":
		return "List resources"
	case "show":
		return "Show resource details"
	case "delete":
		return "Delete a resource"
	case "html":
		return "Print version HTML"
	case "revoke":
		return "Revoke a resource"
	}
	return ""
}

func first(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

func normalizeServer(s string) string {
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		host := s
		if i := strings.Index(host, "/"); i >= 0 {
			host = host[:i]
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if isLoopbackHost(host) {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	return strings.TrimRight(s, "/")
}

// serverURL normalizes a server that the user gave, and rejects one that has
// no host, such as "https://".
func serverURL(s string) (string, error) {
	server := normalizeServer(s)
	if u, err := url.Parse(server); err != nil || u.Hostname() == "" {
		return "", usageError{fmt.Errorf("invalid server %q: give a host, such as slashdocs.example.com", s)}
	}
	return server, nil
}

// isLoopbackHost reports whether host is exactly a loopback address, so we only
// downgrade to http:// for genuine localhost (not e.g. localhost.evil.com).
func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return isLocalhostName(host)
}

// isLocalhostName reports whether host is a name under localhost, such as
// slashdocs.localhost. RFC 6761 keeps these names for this machine.
func isLocalhostName(host string) bool {
	return strings.HasSuffix(strings.ToLower(host), ".localhost")
}

// readFileArg reads the file p, or stdin for "-", and gives its name. Stdin
// has no extension: the --format flag, or the format of the document, says
// what it is.
func readFileArg(p string) ([]byte, string, error) {
	if p == "-" {
		b, err := io.ReadAll(os.Stdin)
		return b, "stdin", err
	}
	//nolint:gosec // G304: p is the explicit document path supplied by the CLI user.
	b, err := os.ReadFile(p)
	return b, filepath.Base(p), err
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func pkceChallenge(v string) string {
	s := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(s[:])
}

func openBrowser(u string) { _ = openBrowserErr(u) }

func openBrowserErr(u string) error {
	if env("SLASHDOCS_NO_BROWSER") != "" {
		return nil
	}
	cmds := [][]string{{"open", u}, {"xdg-open", u}, {"rundll32", "url.dll,FileProtocolHandler", u}}
	var last error
	for _, c := range cmds {
		//nolint:gosec // G204: command names and arguments are fixed URL opener forms; u is passed directly without a shell.
		err := exec.Command(c[0], c[1:]...).Start()
		if err == nil {
			return nil
		}
		last = err
	}
	return fmt.Errorf("could not open browser: %w", last)
}

func parsePrincipal(s string) map[string]any {
	if strings.HasPrefix(s, "sa:") {
		// nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type, not a Google credential.
		return map[string]any{"type": "service_account", "id": strings.TrimPrefix(s, "sa:")}
	}
	v := strings.TrimPrefix(s, "user:")
	if strings.Contains(v, "@") {
		return map[string]any{"type": "user", "email": v}
	}
	return map[string]any{"type": "user", "id": v}
}

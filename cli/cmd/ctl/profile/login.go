package profile

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/beclab/Olares/cli/pkg/auth"
	"github.com/beclab/Olares/cli/pkg/cliconfig"
	"github.com/beclab/Olares/cli/pkg/whoami"
)

type loginOptions struct {
	commonCredFlags
	passwordStdin bool
	totp          string
	noSwitch      bool
}

// NewLoginCommand: `olares-cli profile login --olares-id <id> [...]`
//
// Mode A (password login). Behavior matrix from the design doc:
//   - profile does not exist            → auto-create (with provided overrides)
//   - profile exists, no/expired token  → reuse existing profile, write new token
//   - profile exists, valid token       → reject with `profile remove` hint
//
// Password is read from stdin when --password-stdin is set, otherwise from
// the controlling terminal (with input echoing disabled). Two-factor accounts
// may supply --totp or enter the code at the interactive prompt.
func NewLoginCommand() *cobra.Command {
	o := &loginOptions{}
	cmd := &cobra.Command{
		Use:   "login",
		Short: "log in to an Olares instance with a password (mode A)",
		Long: `Authenticate to an Olares instance using the user's password (and TOTP if 2FA is enabled).

The profile is auto-created on first login. Re-running login against an
already-authenticated profile is rejected; remove the profile first
(` + "`olares-cli profile remove <id>`" + `) and log in again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogin(cmd.Context(), o)
		},
	}
	o.commonCredFlags.bind(cmd)
	cmd.Flags().BoolVar(&o.passwordStdin, "password-stdin", false, "read the password from stdin instead of prompting")
	cmd.Flags().StringVar(&o.totp, "totp", "", "TOTP code for accounts with two-factor authentication enabled")
	cmd.Flags().BoolVar(&o.noSwitch, "no-switch", false, "do not change the current profile after a successful login (useful for scripts)")
	return cmd
}

// bind wires the cred flags onto a cobra.Command. Defined here (not on
// commonCredFlags directly) to keep the import-side flag set identical.
func (f *commonCredFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.olaresID, "olares-id", "", "olaresId, e.g. alice@olares.com (required)")
	cmd.Flags().StringVar(&f.name, "name", "", "optional alias for the profile (defaults to the olaresId)")
	cmd.Flags().StringVar(&f.authURLOverride, "auth-url-override", "", "override the derived auth URL (dev/internal use)")
	cmd.Flags().StringVar(&f.localURLPrefix, "local-url-prefix", "", "label inserted between the auth subdomain and the terminus name (dev/internal use)")
	cmd.Flags().BoolVar(&f.insecureSkipVerify, "insecure-skip-verify", false, "disable TLS verification for HTTP calls under this profile (dev/internal use)")
}

func runLogin(ctx context.Context, o *loginOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id, _, authURL, err := o.commonCredFlags.validateAndDeriveAuthURL()
	if err != nil {
		return err
	}
	// Use the same canonical olaresId `validateAndDeriveAuthURL` just parsed
	// (trimmed, validated) for auth and prompts — not the raw flag value, and
	// not id.TerminusName() (dot form). pkg/auth derives vault/desktop target
	// URLs via olares.ParseID(OlaresID).Local/Domain, which only match
	// "local@domain" (or unqualified) strings; a terminus name string would
	// mis-parse. See auth.LoginRequest and pkg/olares.ID.
	olaresID := string(id)
	o.olaresID = olaresID

	cfg, err := cliconfig.LoadMultiProfileConfig()
	if err != nil {
		return err
	}
	store := auth.NewTokenStore()
	profile, err := ensureProfileWritable(cfg, store, o.commonCredFlags, "log in as", time.Now())
	if err != nil {
		return err
	}

	password, err := readPassword(o.passwordStdin, olaresID)
	if err != nil {
		return err
	}

	// Keep the candidate in memory until both factors succeed.
	if profile.ClientID == "" {
		profile.ClientID = uuid.NewString()
	}
	tok, err := loginWithTOTPPrompt(ctx, auth.LoginRequest{
		CLIClientID: profile.ClientID,
		AuthURL:     authURL,
		LocalName:   id.Local(),
		OlaresID:    olaresID,
		Password:    password,
		TOTP:        o.totp,
		// NeedTwoFactor=true sends targetURL=desktop.<name>/ on
		// /api/firstfactor so Authelia evaluates its 2FA access policy
		// and reports `fa2=true` for accounts that actually have 2FA
		// enabled. Sending the vault targetURL (NeedTwoFactor=false)
		// would silently downgrade the response to fa2=false even on
		// 2FA-enabled accounts, and the user would never be prompted
		// for their TOTP code. This is the CLI's "probe" — auth.Login's
		// gate still uses tok.FA2 only, so non-2FA accounts under the
		// same desktop probe just succeed without a TOTP prompt.
		NeedTwoFactor: true,
		// AcceptCookie mirrors apps/packages/app/src/utils/BindTerminusBusiness.ts
		// L368 (loginTerminus): the web UI always asks Authelia to set
		// the session cookie because it follows up with
		// /api/secondfactor/totp when fa2 fires.
		AcceptCookie:       true,
		InsecureSkipVerify: o.insecureSkipVerify,
	}, olaresID)
	if err != nil {
		return err
	}

	res, err := persistTokenAndProfile(cfg, store, profile, tok, !o.noSwitch)
	if err != nil {
		return err
	}

	fmt.Printf("logged in as %s (profile: %s)\n", olaresID, profile.DisplayName())
	printSwitchNotice(res, profile.DisplayName())
	printStorageNotice(profile.OlaresID)
	// Best-effort: populate the role cache so `settings` preflight checks
	// have something to compare against without a follow-up
	// `profile whoami --refresh`. Failures here downgrade to a stderr
	// warning so a transient backend blip doesn't shadow a successful
	// login (see eagerWhoami doc comment).
	eagerWhoami(ctx, cfg, profile, tok.AccessToken)
	// Best-effort: pre-fill the backend-version cache so version-aware help
	// / subcommand visibility (settings gpu, settings network overlay) is
	// accurate from the first command. Same downgrade-to-warning contract.
	result := eagerBackendVersion(ctx, cfg, profile, tok.AccessToken)
	client := whoami.NewHTTPClientWithToken(id.SettingsURL(profile.LocalURLPrefix), profile.OlaresID, tok.AccessToken, profile.InsecureSkipVerify)
	reportCLIName(ctx, client, result, profile)
	return nil
}

// The existing report endpoint fills an empty name but preserves user edits.
// Earlier releases use a different device model. Never write to it.
func reportCLIName(ctx context.Context, client whoami.Doer, backend *whoami.VersionResult, profile cliconfig.ProfileConfig) {
	if profile.Managed || profile.ClientID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if backend == nil {
		// Desktop may be temporarily unreachable while Settings is available.
		// Verify the same backend through Settings before attempting any write.
		var err error
		backend, err = whoami.FetchAndCacheVersion(ctx, client, nil, profile.OlaresID, time.Now)
		if err != nil {
			return
		}
	}
	if backend.Version == nil || backend.Version.LessThan(semver.MustParse("1.12.9-0")) {
		return
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return
	}
	body := map[string]string{"client_type": "cli", "client_id": profile.ClientID, "device_name": name}
	if err := client.DoJSON(ctx, http.MethodPost, "/api/device", body, nil); err != nil {
		fmt.Fprintln(os.Stderr, "warning: unable to report CLI device name")
	}
}

func loginWithTOTPPrompt(ctx context.Context, req auth.LoginRequest, olaresID string) (*auth.Token, error) {
	if req.TOTP == "" && term.IsTerminal(int(syscall.Stdin)) {
		req.PromptTOTP = func() (string, error) { return promptTOTP(olaresID) }
	}
	return auth.Login(ctx, req)
}

// promptTOTP reads a 6-digit code from the controlling terminal. The code is
// short-lived and not secret-sensitive in the same way a password is, so we
// echo it (matches `gh auth login`, `aws sso login`, kubectl OIDC plugins).
func promptTOTP(olaresID string) (string, error) {
	fmt.Printf("two-factor code for %s: ", olaresID)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read TOTP: %w", err)
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "", errors.New("TOTP code is empty")
	}
	return line, nil
}

// readPassword pulls the password from the requested source. --password-stdin
// reads exactly one line from stdin (newline stripped); the interactive path
// turns off terminal echo. We never log or print the password.
func readPassword(fromStdin bool, olaresID string) (string, error) {
	if fromStdin {
		return readSingleLine(os.Stdin)
	}
	if !term.IsTerminal(int(syscall.Stdin)) {
		return "", errors.New("stdin is not a terminal; pass --password-stdin and pipe the password instead")
	}
	fmt.Printf("password for %s: ", olaresID)
	pw, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	if len(pw) == 0 {
		return "", errors.New("password is empty")
	}
	return string(pw), nil
}

// readSingleLine reads up to and including the first '\n' (or EOF) from r and
// returns the trimmed line. Used for --password-stdin so that
// `printf '%s' "$P" | olares-cli profile login --password-stdin` works
// regardless of whether the input has a trailing newline.
func readSingleLine(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("password is empty")
	}
	return line, nil
}

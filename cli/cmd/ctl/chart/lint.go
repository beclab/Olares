package chart

import (
	"encoding/json"
	"fmt"
	"os"

	pkgchart "github.com/beclab/Olares/cli/pkg/chart"
	"github.com/beclab/Olares/cli/pkg/cmdutil"
	oac "github.com/beclab/oac"
	"github.com/spf13/cobra"
)

type lintOpts struct {
	Output string
	Stage  string

	Owner     string
	Admin     string
	AutoOwner bool

	SkipFolder      bool
	SkipManifest    bool
	SkipResource    bool
	SkipHostPath    bool
	SkipNamespace   bool
	SkipAppData     bool
	SkipSameVersion bool

	WithRBAC            bool
	WithSecurityContext bool
}

func NewCmdChartLint() *cobra.Command {
	o := &lintOpts{AutoOwner: true}
	cmd := &cobra.Command{
		Use:   "lint <path>",
		Short: "Validate a directory or .tgz/.tar.gz as a valid Olares chart",
		Long: `Validate that a chart directory or .tgz / .tar.gz package is a valid
Olares chart. The check runs the same pipeline the app store uses to
ingest a chart:

  - chart folder layout (Chart.yaml / values.yaml / templates / OlaresManifest.yaml)
  - OlaresManifest.yaml structural + cross-field validation
  - helm dry-run + workload-integrity, hostPath, namespace checks
  - container-level resource-limit checks
  - Chart.yaml <-> OlaresManifest.yaml version consistency

The default policy stage is listing. Use --stage installation to check
installation policy instead.

By default the chart is rendered under both owner==admin and owner!=admin
install scenarios; use --owner / --admin (with --auto-owner=false) to pin
a specific scenario instead.

Examples:
  olares-cli chart lint ./my-app
  olares-cli chart lint ./my-app --stage installation
  olares-cli chart lint ./my-app-1.0.0.tgz
  olares-cli chart lint ./my-app --skip-resource
  olares-cli chart lint ./my-app --auto-owner=false --owner alice --admin root`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLint(args[0], o)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&o.Stage, "stage", string(oac.StageListing), "policy stage: listing, installation (listing by default)")
	fs.StringVarP(&o.Output, "output", "o", "text", "output format: text, json (a failure under json is the error envelope on stderr)")
	fs.StringVar(&o.Owner, "owner", "", "set .Values.bfl.username for the helm dry-run (overridden by --auto-owner)")
	fs.StringVar(&o.Admin, "admin", "", "set .Values.admin for the helm dry-run (overridden by --auto-owner)")
	fs.BoolVar(&o.AutoOwner, "auto-owner", true, "lint under both owner==admin and owner!=admin scenarios; ignores --owner/--admin when on")

	fs.BoolVar(&o.SkipFolder, "skip-folder", false, "skip folder-layout check")
	fs.BoolVar(&o.SkipManifest, "skip-manifest", false, "skip OlaresManifest.yaml structural validation")
	fs.BoolVar(&o.SkipResource, "skip-resource", false, "skip container-level resource-limit checks")
	fs.BoolVar(&o.SkipHostPath, "skip-host-path", false, "skip hostPath + rolling-update incompatibility check")
	fs.BoolVar(&o.SkipNamespace, "skip-namespace", false, "deprecated: namespace checks are controlled by OAC policy")
	fs.BoolVar(&o.SkipAppData, "skip-app-data", false, "skip .Values.userspace.appdata cross-check")
	fs.BoolVar(&o.SkipSameVersion, "skip-same-version", false, "skip Chart.yaml <-> OlaresManifest.yaml version match")

	fs.BoolVar(&o.WithRBAC, "with-rbac", false, "deprecated: RBAC checks are controlled by OAC policy")
	fs.BoolVar(&o.WithSecurityContext, "with-security-context", false, "deprecated: security-context checks are controlled by OAC policy")

	_ = fs.MarkDeprecated("skip-namespace", "namespace checks are controlled by OAC policy")
	_ = fs.MarkDeprecated("with-rbac", "RBAC checks are controlled by OAC policy")
	_ = fs.MarkDeprecated("with-security-context", "security-context checks are controlled by OAC policy")

	return cmd
}

func runLint(input string, o *lintOpts) error {
	if stage := lintStage(o); stage != oac.StageListing && stage != oac.StageInstallation {
		return fmt.Errorf("invalid stage %q: expected listing or installation", stage)
	}
	chartDir, cleanup, err := pkgchart.ResolveDir(input)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := oac.Lint(chartDir, buildOACOptions(o)...); err != nil {
		return err
	}
	if cmdutil.OutputIsJSON(o.Output) {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Path string `json:"path"`
			OK   bool   `json:"ok"`
		}{input, true})
	}
	fmt.Fprintf(os.Stdout, "%s: OK\n", input)
	return nil
}

func buildOACOptions(o *lintOpts) []oac.Option {
	opts := []oac.Option{oac.WithStage(lintStage(o))}
	if o.AutoOwner {
		opts = append(opts, oac.WithAutoOwnerScenarios())
	} else {
		if o.Owner != "" {
			opts = append(opts, oac.WithOwner(o.Owner))
		}
		if o.Admin != "" {
			opts = append(opts, oac.WithAdmin(o.Admin))
		}
	}
	if o.SkipFolder {
		opts = append(opts, oac.SkipFolderCheck())
	}
	if o.SkipManifest {
		opts = append(opts, oac.SkipManifestCheck())
	}
	if o.SkipResource {
		opts = append(opts, oac.SkipResourceCheck())
	}
	if o.SkipHostPath {
		opts = append(opts, oac.SkipHostPathCheck())
	}
	if o.SkipAppData {
		opts = append(opts, oac.SkipAppDataCheck())
	}
	if o.SkipSameVersion {
		opts = append(opts, oac.SkipSameVersionCheck())
	}
	return opts
}

// lintStage also defaults programmatic callers to listing policy.
func lintStage(o *lintOpts) oac.Stage {
	if o.Stage == "" {
		return oac.StageListing
	}
	return oac.Stage(o.Stage)
}

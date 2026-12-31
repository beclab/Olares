package workload

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/beclab/Olares/cli/cmd/ctl/cluster/internal/clusteropts"
	"github.com/beclab/Olares/cli/pkg/cliconfig"
	"github.com/beclab/Olares/cli/pkg/cmdutil"
	"github.com/beclab/Olares/cli/pkg/containerdimages"
	"github.com/beclab/Olares/cli/pkg/imageref"
	"github.com/beclab/Olares/cli/pkg/whoami"
)

// containerdImagesVerb is the human-readable verb interpolated into the
// admin role-gate / permission-error hints.
const containerdImagesVerb = "list local containerd images"

// NewDoctorImagesCommand backs `olares-cli doctor images` — a local
// containerd image inventory annotated with how many workload container
// references point at each image. `--unused` narrows the view to images
// nothing references (orphans / prune candidates).
func NewDoctorImagesCommand(f *cmdutil.Factory) *cobra.Command {
	o := clusteropts.NewClusterOptions(f)
	var (
		namespace     string
		labelSelector string
		registry      string
		unusedOnly    bool
	)
	cmd := &cobra.Command{
		Use:   "images",
		Short: "local containerd images with workload reference counts",
		Long: `List local containerd images (Settings -> Advanced) annotated with
how many workload pod-template references point at each one, across
Deployment / StatefulSet / DaemonSet / Job / CronJob.

The image list covers the node serving the request. References include
regular and init containers in every visible workload template, including
paused apps. Digest references match across registries. Use -n or -l to
limit the reference count to selected workloads.

--unused lists unpinned images with zero matching references, largest
first. The size sum (reclaimable_bytes) may count shared layers more
than once and excludes unpacked snapshots.

Settings checks the entire cluster before pruning. It also protects
images referenced by local containers, including exited containers and
Pods outside the five workload types above. An image shown by --unused
may therefore be retained during cleanup.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return runDoctorImages(c.Context(), f, o, namespace, labelSelector, registry, unusedOnly)
		},
	}
	cmd.Flags().StringVarP(&namespace, "namespace", "n", "", "scope workloads to a single namespace (default: all namespaces visible to your profile)")
	cmd.Flags().StringVarP(&labelSelector, "label", "l", "", "label selector to filter workloads (K8s syntax)")
	cmd.Flags().StringVar(&registry, "registry", "", "filter local images by registry before comparison")
	cmd.Flags().BoolVar(&unusedOnly, "unused", false, "show only unpinned images with zero workload references")
	o.AddOutputFlags(cmd)
	return cmd
}

// imageUsage is one local image plus the workload references that point
// at it. Image is embedded so id/size/repo_tags/repo_digests stay at the
// top level of the JSON object.
type imageUsage struct {
	containerdimages.Image
	Refs   int                `json:"refs"`
	UsedBy []workloadImageRef `json:"used_by,omitempty"`
}

func runDoctorImages(ctx context.Context, f *cmdutil.Factory, o *clusteropts.ClusterOptions, namespace, labelSelector, registry string, unusedOnly bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// /api/containerd/images is admin-floor (mirrors `settings advanced
	// images`). Soft-gate on the cached role and translate a server 403
	// into the same refresh-and-retry hint.
	if err := gateContainerdImages(ctx, f); err != nil {
		return err
	}
	local, err := containerdimages.List(ctx, f, registry)
	if err != nil {
		return wrapContainerdImagesErr(ctx, f, err)
	}

	// A usage / unused verdict is only meaningful over a complete scan,
	// so always drain every page of every kind.
	p := &clusteropts.PaginationOptions{Limit: 100, Page: 1, All: true}
	collected, _, err := fetchWorkloads(ctx, o, p, namespace, KindAll, labelSelector, true)
	if err != nil {
		return err
	}
	refs := collectWorkloadImageRefs(collected)
	scan := summarizeImageScan(collected, p)

	batchRefs, batchScan, err := fetchBatchImageRefs(ctx, o, p, namespace, labelSelector, batchKinds)
	if err != nil {
		return err
	}
	refs = append(refs, batchRefs...)
	scan = append(scan, batchScan...)

	usage := computeImageUsage(local, refs)
	summary := summarizeImageUsage(usage)
	if unusedOnly {
		usage = filterUnused(usage)
		sortBySizeDesc(usage)
	}

	if o.IsJSON() {
		return o.PrintJSON(struct {
			Images     []imageUsage        `json:"images"`
			Summary    imageUsageSummary   `json:"summary"`
			UnusedOnly bool                `json:"unused_only,omitempty"`
			Scan       []workloadImageScan `json:"scan"`
		}{Images: usage, Summary: summary, UnusedOnly: unusedOnly, Scan: scan})
	}
	if o.Quiet {
		return nil
	}
	return renderImageUsageTable(usage, summary, unusedOnly, o.NoHeaders)
}

func (u imageUsage) unused() bool {
	return u.Refs == 0 && !u.Pinned
}

// ReclaimableBytes is the sum of CRI image sizes, not a filesystem delta.
type imageUsageSummary struct {
	Total            int   `json:"total"`
	Unused           int   `json:"unused"`
	ReclaimableBytes int64 `json:"reclaimable_bytes"`
}

func summarizeImageUsage(usage []imageUsage) imageUsageSummary {
	s := imageUsageSummary{Total: len(usage)}
	for _, u := range usage {
		if u.unused() {
			s.Unused++
			s.ReclaimableBytes += u.Size
		}
	}
	return s
}

func sortBySizeDesc(usage []imageUsage) {
	sort.SliceStable(usage, func(i, j int) bool {
		if usage[i].Size != usage[j].Size {
			return usage[i].Size > usage[j].Size
		}
		ti, tj := firstRepoTag(usage[i].Image), firstRepoTag(usage[j].Image)
		if ti != tj {
			return ti < tj
		}
		return usage[i].ID < usage[j].ID
	})
}

// computeImageUsage joins local images with workload references, counting
// distinct references per image (digest- and tag-aware) and skipping
// runtime-pinned pause images. Output is deterministically sorted.
func computeImageUsage(images []containerdimages.Image, refs []workloadImageRef) []imageUsage {
	keyToRefs := map[string][]int{}
	for i, ref := range refs {
		for _, key := range imageref.MatchKeys(ref.Image) {
			keyToRefs[key] = append(keyToRefs[key], i)
		}
	}
	var out []imageUsage
	for _, image := range images {
		if imageref.IsSandbox(image.RepoTags) {
			continue
		}
		seen := map[int]struct{}{}
		for _, key := range imageref.LocalKeys(image.ID, image.RepoTags, image.RepoDigests) {
			for _, idx := range keyToRefs[key] {
				seen[idx] = struct{}{}
			}
		}
		u := imageUsage{Image: image, Refs: len(seen)}
		for idx := range seen {
			u.UsedBy = append(u.UsedBy, refs[idx])
		}
		sortImageRefs(u.UsedBy)
		out = append(out, u)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := firstRepoTag(out[i].Image), firstRepoTag(out[j].Image)
		if ti != tj {
			return ti < tj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func filterUnused(usage []imageUsage) []imageUsage {
	var out []imageUsage
	for _, u := range usage {
		if u.unused() {
			out = append(out, u)
		}
	}
	return out
}

func firstRepoTag(image containerdimages.Image) string {
	if len(image.RepoTags) > 0 {
		return image.RepoTags[0]
	}
	return ""
}

// gateContainerdImages short-circuits when the cached role is provably
// below admin, mirroring settings/internal/preflight.Gate (which we
// cannot import from here). Any local lookup failure falls through so a
// flaky cache never blocks a legitimate call — the server stays
// authoritative via wrapContainerdImagesErr.
func gateContainerdImages(ctx context.Context, f *cmdutil.Factory) error {
	if f == nil {
		return nil
	}
	rp, err := f.ResolveProfile(ctx)
	if err != nil || rp == nil {
		return nil
	}
	cfg, err := cliconfig.LoadMultiProfileConfig()
	if err != nil || cfg == nil {
		return nil
	}
	return whoami.PreflightRole(cfg, rp.OlaresID, whoami.RoleAdmin, containerdImagesVerb)
}

func wrapContainerdImagesErr(ctx context.Context, f *cmdutil.Factory, err error) error {
	if err == nil {
		return nil
	}
	var olaresID string
	if f != nil {
		if rp, rerr := f.ResolveProfile(ctx); rerr == nil && rp != nil {
			olaresID = rp.OlaresID
		}
	}
	return whoami.WrapPermissionErr(err, olaresID, containerdImagesVerb)
}

func renderImageUsageTable(usage []imageUsage, summary imageUsageSummary, unusedOnly, noHeaders bool) error {
	if len(usage) == 0 {
		if unusedOnly {
			fmt.Fprintln(os.Stdout, "no unused images")
		} else {
			fmt.Fprintln(os.Stdout, "no images")
		}
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if !noHeaders {
		fmt.Fprintln(tw, "ID\tSIZE\tREFS\tREPO TAGS")
	}
	for _, u := range usage {
		tags := "-"
		if len(u.RepoTags) > 0 {
			tags = strings.Join(u.RepoTags, ",")
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n",
			containerdimages.ShortID(u.ID), containerdimages.HumanBytes(u.Size), u.Refs, tags)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	printImageUsageSummary(summary, unusedOnly)
	return nil
}

// printImageUsageSummary writes the prune-decision footer to stderr so
// it never pollutes the parseable table on stdout.
func printImageUsageSummary(summary imageUsageSummary, unusedOnly bool) {
	size := containerdimages.HumanBytes(summary.ReclaimableBytes)
	if unusedOnly {
		fmt.Fprintf(os.Stderr, "(%d unused images totaling %s)\n", summary.Unused, size)
		return
	}
	fmt.Fprintf(os.Stderr, "(%d images · %d unused totaling %s)\n", summary.Total, summary.Unused, size)
}

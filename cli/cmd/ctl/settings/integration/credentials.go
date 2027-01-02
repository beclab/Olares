package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/beclab/Olares/cli/pkg/cmdutil"
)

const credentialsPath = "/api/integration/credentials"

type cookieReaders struct {
	Mode string   `json:"mode"`
	List []string `json:"list"`
}

type credentialRecord struct {
	ID        string         `json:"id"`
	Revision  int64          `json:"revision"`
	Kind      string         `json:"kind"`
	Site      string         `json:"site"`
	Provider  string         `json:"provider"`
	Name      string         `json:"name"`
	Account   string         `json:"account"`
	Status    string         `json:"status"`
	ExpiresAt int64          `json:"expires_at"`
	Default   bool           `json:"default"`
	Readers   *cookieReaders `json:"readers"`
}

// NewCredentialsCommand manages the metadata of stored accounts and site
// cookies. Secret values are never requested.
func NewCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "stored accounts and site cookies, without their secret values",
		Long: `List the accounts and site cookies Olares keeps for you, and choose which
cookie account is used. Secret values are never printed.

Subcommands:
  list
  delete      <id>
  set-default <id>
  set-readers <id> [--only <service>]...
`,
	}
	cmd.SilenceUsage = true
	cmd.AddCommand(
		newCredentialsListCommand(f),
		newCredentialsDeleteCommand(f),
		newCredentialsDefaultCommand(f),
		newCredentialsReadersCommand(f),
	)
	return cmd
}

func newCredentialsListCommand(f *cmdutil.Factory) *cobra.Command {
	var output, kind, site string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "list stored accounts and site cookies",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			format, err := parseFormat(output)
			if err != nil {
				return err
			}
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			return listCredentials(c.Context(), pc.doer, kind, site, format)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "only these kinds, comma separated: oauth2, api_key, custom_credential, cookie")
	cmd.Flags().StringVar(&site, "site", "", "only these sites, comma separated, for example youtube.com")
	addOutputFlag(cmd, &output)
	return cmd
}

func listCredentials(ctx context.Context, d Doer, kind, site string, format Format) error {
	query := url.Values{}
	if kind != "" {
		query.Set("kind", kind)
	}
	if site != "" {
		query.Set("site", site)
	}
	path := credentialsPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var raw json.RawMessage
	if err := doGetEnvelope(ctx, d, path, &raw); err != nil {
		return err
	}
	if format == FormatJSON {
		return printJSON(os.Stdout, raw)
	}
	var page struct {
		Items     []credentialRecord `json:"items"`
		Migration *struct {
			State   string `json:"state"`
			Skipped int    `json:"skipped"`
		} `json:"migration"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return fmt.Errorf("decode credentials: %w", err)
	}
	if m := page.Migration; m != nil && (m.State != "done" || m.Skipped > 0) {
		fmt.Printf("Migration: %s, %d record(s) skipped\n", m.State, m.Skipped)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tKIND\tSITE\tACCOUNT\tSTATUS\tEXPIRES\tDEFAULT\tREADERS")
	for _, c := range page.Items {
		account, readers, expires := c.Name, "-", "-"
		if c.Kind == "cookie" {
			account, readers = c.Account, "all permitted"
			if c.Readers != nil && c.Readers.Mode == "only" {
				readers = nonEmpty(strings.Join(c.Readers.List, ","))
			}
		}
		if c.ExpiresAt > 0 {
			expires = time.UnixMilli(c.ExpiresAt).Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			c.ID, c.Kind, nonEmpty(c.Site), nonEmpty(account), c.Status, expires, boolStr(c.Default), readers)
	}
	return tw.Flush()
}

func newCredentialsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "delete a stored account, or one cookie account of a site",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			path := credentialsPath + "/" + url.PathEscape(args[0])
			if err := doMutateEnvelope(c.Context(), pc.doer, "DELETE", path, nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted %s.\n", args[0])
			return nil
		},
	}
}

func newCredentialsDefaultCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "set-default <id>",
		Short: "use this cookie account when a service names none",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			return patchCookie(c.Context(), pc.doer, args[0], map[string]any{"default": true})
		},
	}
}

func newCredentialsReadersCommand(f *cmdutil.Factory) *cobra.Command {
	var only []string
	var none bool
	cmd := &cobra.Command{
		Use:   "set-readers <id>",
		Short: "choose which services may read one cookie account",
		Long: `Choose which services may read one cookie account. Without flags every
service permitted by "grants" may read it. A service left out here cannot read
the account even when its grant covers the site.

Examples:
  olares-cli settings integration credentials set-readers c_abc --only service:download-server
  olares-cli settings integration credentials set-readers c_abc --none
  olares-cli settings integration credentials set-readers c_abc
`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			readers := cookieReaders{Mode: "default", List: []string{}}
			if none || len(only) > 0 {
				readers = cookieReaders{Mode: "only", List: append([]string{}, only...)}
			}
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			return patchCookie(c.Context(), pc.doer, args[0], map[string]any{"readers": readers})
		},
	}
	cmd.Flags().StringSliceVar(&only, "only", nil, "a service that may read it, repeatable")
	cmd.Flags().BoolVar(&none, "none", false, "let no service read it")
	cmd.MarkFlagsMutuallyExclusive("only", "none")
	return cmd
}

func patchCookie(ctx context.Context, d Doer, id string, change map[string]any) error {
	var current credentialRecord
	if err := doGetEnvelope(ctx, d, credentialsPath+"/"+url.PathEscape(id), &current); err != nil {
		return err
	}
	if current.Kind != "cookie" {
		return fmt.Errorf("%s is not a cookie account", id)
	}
	change["revision"] = current.Revision
	if err := doMutateEnvelope(ctx, d, "PATCH", "/api/integration/cookies/"+url.PathEscape(id), change, nil); err != nil {
		return err
	}
	fmt.Printf("Updated %s (%s).\n", current.Account, current.Site)
	return nil
}

const grantsPath = "/api/integration/grants"

type credentialGrant struct {
	Grantee  string   `json:"grantee"`
	Revision int64    `json:"revision"`
	Scopes   []string `json:"scopes"`
	Allowed  []string `json:"allowed"`
}

// NewGrantsCommand manages what system services may read.
func NewGrantsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "grants",
		Short: "what system services may read from your accounts and cookies",
		Long: `Show and change what system services may read from your stored accounts and
cookies.

Subcommands:
  list
  set   <service> (--scope <scope>... | --none)
  reset <service>
`,
	}
	cmd.SilenceUsage = true
	cmd.AddCommand(newGrantsListCommand(f), newGrantsSetCommand(f), newGrantsResetCommand(f))
	return cmd
}

func newGrantsListCommand(f *cmdutil.Factory) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "list what each system service may read",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			format, err := parseFormat(output)
			if err != nil {
				return err
			}
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			grants, err := fetchGrants(c.Context(), pc.doer)
			if err != nil {
				return err
			}
			if format == FormatJSON {
				return printJSON(os.Stdout, grants)
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "SERVICE\tGRANTED\tALLOWED AT MOST")
			for _, g := range grants {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", g.Grantee,
					nonEmpty(strings.Join(g.Scopes, ",")), strings.Join(g.Allowed, ","))
			}
			return tw.Flush()
		},
	}
	addOutputFlag(cmd, &output)
	return cmd
}

func fetchGrants(ctx context.Context, d Doer) ([]credentialGrant, error) {
	var page struct {
		Grants []credentialGrant `json:"grants"`
	}
	err := doGetEnvelope(ctx, d, grantsPath, &page)
	return page.Grants, err
}

func newGrantsSetCommand(f *cmdutil.Factory) *cobra.Command {
	var scopes []string
	var none bool
	cmd := &cobra.Command{
		Use:   "set <service>",
		Short: "replace what a system service may read",
		Long: `Replace what a system service may read. A scope is one of:

  provider:<name>    every account of that provider, for example provider:google
  credential:<id>    one account; for a cookie, the account used for its site
  cookie:*           the cookies of every site
  cookie:<site>      the cookies of one site, for example cookie:youtube.com

Only scopes within the service's allowed list are accepted. Turning a service
off stops the features that depend on it: without files-server the cloud drive
disappears from Files, without download-server no cookie is used for downloads.

Examples:
  olares-cli settings integration grants set service:download-server --scope cookie:youtube.com
  olares-cli settings integration grants set service:search3 --none
`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if none == (len(scopes) > 0) {
				return fmt.Errorf("pass --scope at least once, or --none to turn the service off")
			}
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			return changeGrant(c.Context(), pc.doer, args[0], func(credentialGrant) []string {
				return append([]string{}, scopes...)
			})
		},
	}
	cmd.Flags().StringSliceVar(&scopes, "scope", nil, "a scope to grant, repeatable")
	cmd.Flags().BoolVar(&none, "none", false, "let the service read nothing")
	return cmd
}

func newGrantsResetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "reset <service>",
		Short: "restore everything a system service is allowed to read",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			pc, err := prepareSettings(c.Context(), f)
			if err != nil {
				return err
			}
			return changeGrant(c.Context(), pc.doer, args[0], func(g credentialGrant) []string {
				return g.Allowed
			})
		},
	}
}

func changeGrant(ctx context.Context, d Doer, grantee string, scopes func(credentialGrant) []string) error {
	grants, err := fetchGrants(ctx, d)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(grants, func(g credentialGrant) bool { return g.Grantee == grantee })
	if i < 0 {
		names := make([]string, len(grants))
		for j, g := range grants {
			names[j] = g.Grantee
		}
		return fmt.Errorf("unknown service %q (known: %s)", grantee, strings.Join(names, ", "))
	}
	var saved credentialGrant
	if err := doMutateEnvelope(ctx, d, "PUT", grantsPath+"/"+url.PathEscape(grantee), map[string]any{
		"revision": grants[i].Revision,
		"scopes":   scopes(grants[i]),
	}, &saved); err != nil {
		return err
	}
	fmt.Printf("%s may read: %s\n", grantee, nonEmpty(strings.Join(saved.Scopes, ", ")))
	return nil
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
)

const orgsUsage = `usage: emctl orgs check --config FILE`

// cmdOrgs checks an organisations file for emserver --orgs (ADR-0018) without starting a server:
// the format, that no two organisations share a store, watcher directory or credential file (also
// through links), that every credential file parses, and that no API token or grant token is in
// two organisations' files. It prints what each organisation's files hold, never a secret.
func cmdOrgs(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, orgsUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("orgs check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	config := fs.String("config", "", "organisations file (JSON) as given to emserver --orgs")
	if err := fs.Parse(args[1:]); err != nil {
		return errors.Join(errUsage, err)
	}
	if fs.NArg() != 0 || *config == "" {
		fmt.Fprintln(stderr, orgsUsage)
		return errUsage
	}
	list, err := orgs.Load(*config)
	if err != nil {
		return err
	}
	sums, err := orgs.CheckCredentials(list)
	if err != nil {
		return err
	}
	count := func(has bool, n int) string {
		if !has {
			return "-"
		}
		return fmt.Sprint(n)
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tSTORE\tTOKENS\tPEOPLE\tGRANTS\tWATCH DIR")
	for i, o := range list {
		s := sums[i]
		watch := o.WatchDir
		if watch == "" {
			watch = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", o.ID, o.Name, o.Store, count(s.HasTokens, s.Tokens),
			count(s.HasRoles, s.People), count(s.HasGrants, s.Grants), watch)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%d organisation(s): OK. People need a role in an organisation's roles file to sign in to it, and emserver --orgs needs --oidc-issuer for that.\n", len(list))
	return nil
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

const tokensUsage = /* #nosec G101 -- usage text, not a credential */ `usage: emctl tokens new    --name NAME --file FILE [--expires 90d|never] [--scope read|pack:generate|alerts:admin]...
       emctl tokens list   --file FILE
       emctl tokens revoke --name NAME --file FILE`

// cmdTokens manages API tokens for emserver --api-tokens (ADR-0010). The file holds SHA-256
// hashes only; a new token is printed once and cannot be shown again. --scope (repeatable,
// ADR-0013) sets what the token may do; without it the token has the scope read.
func cmdTokens(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, tokensUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("tokens "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "token file (JSON Lines of hashes; created with mode 0600)")
	name := fs.String("name", "", "token name (1-64 of A-Z a-z 0-9 . _ -), shown in the server's audit log")
	expires := fs.String("expires", "90d", "new: lifetime of the token, in days (30d) or a Go duration (12h), or never")
	var scopes stringList
	fs.Var(&scopes, "scope", "new: what the token may do: "+strings.Join(authz.ScopeNames(), ", ")+"; repeatable (default read)")
	if err := fs.Parse(args[1:]); err != nil {
		return errors.Join(errUsage, err) // flag has printed the problem
	}
	needName := args[0] != "list"
	expSet := false
	fs.Visit(func(f *flag.Flag) { expSet = expSet || f.Name == "expires" })
	if fs.NArg() != 0 || *file == "" || (needName && *name == "") || (!needName && *name != "") || ((expSet || len(scopes) > 0) && args[0] != "new") {
		fmt.Fprintln(stderr, tokensUsage)
		return errUsage
	}
	switch args[0] {
	case "new":
		now := time.Now()
		var exp time.Time
		if *expires != "never" {
			d, err := parseLifetime(*expires)
			if err != nil {
				fmt.Fprintf(stderr, "emctl tokens new: %v\n%s\n", err, tokensUsage)
				return errUsage
			}
			exp = now.Add(d)
		}
		granted := authz.Sorted(authz.DefaultTokenScopes)
		if len(scopes) > 0 {
			norm, err := authz.NormalizeScopes(scopes)
			if err != nil {
				fmt.Fprintf(stderr, "emctl tokens new: %v\n%s\n", err, tokensUsage)
				return errUsage
			}
			granted = authz.Sorted(norm)
		}
		tok, err := apitoken.AddScoped(*file, *name, now, exp, scopes)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, tok)
		until := "never expires"
		if !exp.IsZero() {
			until = "expires " + exp.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(stderr, "API token %q created (scopes %s; %s); its SHA-256 is in %s.\n", *name, strings.Join(granted, ","), until, *file)
		fmt.Fprintln(stderr, "Store the token above now (for example in a secrets manager). It is shown only once and cannot be recovered; if it is lost, revoke it and create a new one.")
		return nil
	case "list":
		entries, err := apitoken.ReadFile(*file)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, e := range entries {
			exp := e.Expires
			switch {
			case exp == "":
				exp = "never"
			case e.Expired(now):
				exp += " (expired)"
			}
			fmt.Fprintf(stdout, "%s\tcreated %s\texpires %s\tscopes %s\n", e.Name, e.Created, exp, strings.Join(authz.Sorted(e.EffectiveScopes()), ","))
		}
		return nil
	case "revoke":
		if err := apitoken.Remove(*file, *name); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "API token %q revoked; a running emserver stops accepting it on its next request.\n", *name)
		return nil
	}
	fmt.Fprintf(stderr, "emctl tokens: unknown subcommand %q\n%s\n", args[0], tokensUsage)
	return errUsage
}

// parseLifetime parses a token lifetime: whole days ("90d") or a positive Go duration ("12h").
func parseLifetime(s string) (time.Duration, error) {
	var d time.Duration
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days <= 0 || days > 3650 {
			return 0, fmt.Errorf("--expires %q: use 1d to 3650d, a duration such as 12h, or never", s)
		}
		d = time.Duration(days) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil || d <= 0 {
			return 0, fmt.Errorf("--expires %q: use 1d to 3650d, a duration such as 12h, or never", s)
		}
	}
	return d, nil
}

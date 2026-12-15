package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
)

const tokensUsage = /* #nosec G101 -- usage text, not a credential */ `usage: emctl tokens new    --name NAME --file FILE
       emctl tokens list   --file FILE
       emctl tokens revoke --name NAME --file FILE`

// cmdTokens manages API tokens for emserver --api-tokens (ADR-0010). The file holds SHA-256
// hashes only; a new token is printed once and cannot be shown again.
func cmdTokens(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, tokensUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("tokens "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "token file (JSON Lines of hashes; created with mode 0600)")
	name := fs.String("name", "", "token name (1-64 of A-Z a-z 0-9 . _ -), shown in the server's audit log")
	if err := fs.Parse(args[1:]); err != nil {
		return errors.Join(errUsage, err) // flag has printed the problem
	}
	needName := args[0] != "list"
	if fs.NArg() != 0 || *file == "" || (needName && *name == "") || (!needName && *name != "") {
		fmt.Fprintln(stderr, tokensUsage)
		return errUsage
	}
	switch args[0] {
	case "new":
		tok, err := apitoken.Add(*file, *name, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, tok)
		fmt.Fprintf(stderr, "API token %q created; its SHA-256 is in %s.\n", *name, *file)
		fmt.Fprintln(stderr, "Store the token above now (for example in a secrets manager). It is shown only once and cannot be recovered; if it is lost, revoke it and create a new one.")
		return nil
	case "list":
		entries, err := apitoken.ReadFile(*file)
		if err != nil {
			return err
		}
		for _, e := range entries {
			fmt.Fprintf(stdout, "%s\t%s\n", e.Name, e.Created)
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

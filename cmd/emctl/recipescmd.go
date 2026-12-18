package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/hassaankhalid225/evidence-mesh/internal/recipe"
)

// cmdRecipes lists, shows and validates collection recipe documents (recipe/v1, PRD F-REC-02):
//
//	emctl recipes list                 built-in recipes with their recipe hashes
//	emctl recipes show NAME TYPE       one built-in recipe as the plan records it (JSON)
//	emctl recipes validate FILE...     parse and validate recipe documents (exit 1 if one fails)
//	emctl recipes schema               the recipe/v1 JSON Schema
func cmdRecipes(_ context.Context, args []string, stdout, stderr io.Writer) error {
	usage := func() error {
		fmt.Fprintln(stderr, "usage: emctl recipes list | show NAME EVIDENCE-TYPE | validate FILE... | schema")
		return errUsage
	}
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return usage()
		}
		bs, err := recipe.Builtin()
		if err != nil {
			return err
		}
		for _, b := range bs {
			r := b.Document.Recipe()
			h, err := recipe.Hash(r)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%-30s %-6s %-22s %-6s %-9s %s\n", b.File, r.Provider, r.Name, r.EvidenceType, r.Method, h)
		}
		return nil
	case "show":
		if len(args) != 3 {
			return usage()
		}
		bs, err := recipe.Builtin()
		if err != nil {
			return err
		}
		for _, b := range bs {
			if r := b.Document.Recipe(); r.Name == args[1] && r.EvidenceType == args[2] {
				e := json.NewEncoder(stdout)
				e.SetIndent("", "  ")
				return e.Encode(r)
			}
		}
		return fmt.Errorf("no built-in recipe %s for evidence type %q (see `emctl recipes list`)", args[1], args[2])
	case "validate":
		if len(args) < 2 {
			return usage()
		}
		failed := 0
		for _, path := range args[1:] {
			d, err := recipe.LoadFile(path)
			if err != nil {
				failed++
				fmt.Fprintf(stdout, "FAIL  %s: %v\n", path, err)
				continue
			}
			h, err := recipe.Hash(d.Recipe())
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "ok    %s: %s (%s/%s, %s) %s\n", path, d.Metadata.Name, d.Spec.Provider, d.Spec.EvidenceType, d.Spec.Method, h)
		}
		if failed > 0 {
			return errors.New(fmt.Sprint(failed, " recipe document(s) failed validation"))
		}
		return nil
	case "schema":
		if len(args) != 1 {
			return usage()
		}
		_, err := stdout.Write(recipe.Schema())
		return err
	}
	return usage()
}

// Command l10n-check is a CI quality gate for localization files. It runs
// the same QA rules as the review service on .ts/.xlf files and exits
// non-zero if any translation would break the UI (missing placeholders,
// broken markup, text overflowing its length budget, translated feature
// names). Run it in Jenkins before a firmware build picks up translations.
//
//	l10n-check -glossary samples/glossary.json translations/*.ts
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/shifatghazi/localeforge/internal/formats"
	"github.com/shifatghazi/localeforge/internal/qa"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("l10n-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	glossaryPath := fs.String("glossary", "", "glossary JSON file")
	strict := fs.Bool("strict", false, "treat warnings as errors")
	requireComplete := fs.Bool("require-complete", false, "fail if any string is untranslated or unapproved")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: l10n-check [-glossary file] [-strict] [-require-complete] FILE...")
		return 2
	}
	g, err := qa.LoadGlossary(*glossaryPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	var files, units, errorsN, warningsN, incomplete int
	for _, path := range fs.Args() {
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		doc, err := formats.Parse(path, data)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", path, err)
			return 2
		}
		files++
		for _, u := range doc.Units {
			units++
			if u.Target == "" || u.State != formats.StateApproved {
				incomplete++
				if *requireComplete {
					errorsN++
					fmt.Fprintf(stdout, "%s: ERROR [incomplete] %s / %q is not translated and approved\n", path, u.Context, u.Source)
				}
				if u.Target == "" {
					continue
				}
			}
			for _, is := range qa.Check(qa.Input{Source: u.Source, Target: u.Target, Locale: doc.TargetLang, MaxLen: u.MaxLen, Glossary: g}) {
				level := "WARN"
				if is.Severity == qa.Error || *strict {
					level = "ERROR"
					errorsN++
				} else {
					warningsN++
				}
				fmt.Fprintf(stdout, "%s: %s [%s] %s / %q -> %q: %s\n", path, level, is.Code, u.Context, u.Source, u.Target, is.Message)
			}
		}
	}
	fmt.Fprintf(stdout, "\nchecked %d strings in %d files: %d errors, %d warnings, %d not yet approved\n",
		units, files, errorsN, warningsN, incomplete)
	if errorsN > 0 {
		fmt.Fprintln(stdout, strings.Repeat("-", 60))
		fmt.Fprintln(stdout, "FAIL: fix the errors above before these translations ship")
		return 1
	}
	fmt.Fprintln(stdout, "PASS")
	return 0
}

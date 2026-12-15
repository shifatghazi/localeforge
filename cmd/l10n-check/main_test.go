package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestGatePassesCleanSamples(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"-glossary", "../../samples/glossary.json", "../../samples/vehicle_ui_de.ts", "../../samples/release_notes_fr.xlf"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "PASS") {
		t.Fatalf("output: %s", out.String())
	}
}

func TestGateFailsBrokenFile(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"-glossary", "../../samples/glossary.json", "../../samples/bad/vehicle_ui_de_broken.ts"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out.String())
	}
	for _, want := range []string{"placeholder_mismatch", "too_long", "do_not_translate", "FAIL"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestGateRequireComplete(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"-require-complete", "../../samples/vehicle_ui_de.ts"}, &out, &errOut)
	if code != 1 || !strings.Contains(out.String(), "[incomplete]") {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
}

func TestGateUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

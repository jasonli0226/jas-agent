package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/scenario"
)

// checkReport is jas bootstrap --check --json's output.
type checkReport struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Valid  bool   `json:"valid"`
	Error  string `json:"error"`
}

// bootstrapCheck validates root's scenario file the way jas run does and
// exits 2 when it is invalid. It needs no trust: the file is parsed, and no
// command it names runs.
func bootstrapCheck(root string, asJSON bool, out io.Writer) error {
	raw, err := readScenarioFile(root)
	if err == nil {
		_, err = parseScenario(raw)
	}
	rep := checkReport{Path: scenario.File, Exists: raw != nil, Valid: err == nil}
	var exit error
	if err != nil {
		reason := core.SanitizeText(err.Error())
		rep.Error = reason
		exit = &core.ExitError{Code: core.ExitUsage, Reason: reason}
	}
	if asJSON {
		// The error can quote the file, so it is redacted as report() does
		// for the stderr line.
		redactor := reportRedactor
		if redactor == nil {
			redactor = newRedactor(os.Getenv("JAS_API_KEY"))
		}
		rep.Error = redactor.Redact(rep.Error)
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
		return exit
	}
	switch {
	case exit != nil:
		return exit
	case !rep.Exists:
		fmt.Fprintf(out, "jas bootstrap: no %s\n", scenario.File)
	default:
		fmt.Fprintf(out, "jas bootstrap: %s is valid\n", scenario.File)
	}
	return nil
}

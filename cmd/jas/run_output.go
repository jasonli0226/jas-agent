package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/jsonschema"
)

const (
	maxSchemaBytes  = 64 << 10
	maxOutputBytes  = 1 << 20 // keeps output_checked far below the event log's line limit
	maxOutputErrors = 20
)

// outputSpec is the compiled --output-schema and the optional -o target. With
// -o alone, schema is nil and the file receives the plain final message.
type outputSpec struct {
	schema *jsonschema.Schema
	text   string // schema file text, for the system prompt
	hash   string // sha256 hex of the file bytes
	out    string // -o path, "" when none

	// pending is the latest round's file content; the composed check writes
	// it only when every check of that round passed.
	pending []byte
}

// loadOutputSpec validates both flags before the event log opens; every
// failure is a usage error. It returns nil when neither flag is set.
func loadOutputSpec(schemaPath, outPath string) (*outputSpec, error) {
	if schemaPath == "" {
		if outPath == "" {
			return nil, nil
		}
		if err := checkOutputDir(outPath); err != nil {
			return nil, err
		}
		return &outputSpec{out: outPath}, nil
	}
	data, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil, usageErr("--output-schema: %v", err)
	}
	if len(data) > maxSchemaBytes {
		return nil, usageErr("--output-schema: %s is larger than %d bytes", schemaPath, maxSchemaBytes)
	}
	schema, err := jsonschema.Compile(data)
	if err != nil {
		return nil, usageErr("--output-schema %s: %v", schemaPath, err)
	}
	if outPath != "" {
		if err := checkOutputDir(outPath); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(data)
	return &outputSpec{schema: schema, text: string(data), hash: hex.EncodeToString(sum[:]), out: outPath}, nil
}

func checkOutputDir(outPath string) error {
	fi, err := os.Stat(filepath.Dir(outPath))
	if err != nil {
		return usageErr("-o %s: %v", outPath, err)
	}
	if !fi.IsDir() {
		return usageErr("-o %s: %s is not a directory", outPath, filepath.Dir(outPath))
	}
	return nil
}

// systemNote is the system-prompt section that tells the model the answer
// shape; without a schema there is none.
func (o *outputSpec) systemNote() string {
	if o.schema == nil {
		return ""
	}
	return "Your final reply must be a single JSON value that matches the JSON Schema below, " +
		"with no prose before or after it.\n\n" + o.text
}

// extractJSON returns the JSON text of the final reply: the whole text, or
// the body of the one fenced code block.
func extractJSON(final string) (string, error) {
	text := strings.TrimSpace(final)
	if len(text) <= maxOutputBytes {
		if _, err := jsonschema.Decode([]byte(text)); err == nil {
			return text, nil
		}
	}
	blocks := codeBlocks(text)
	switch {
	case len(blocks) == 0:
		if len(text) > maxOutputBytes {
			return "", errors.New("output too large")
		}
		return "", errors.New("final reply is not JSON")
	case len(blocks) > 1:
		return "", fmt.Errorf("found %d code blocks, expected one", len(blocks))
	}
	body := strings.TrimSpace(blocks[0])
	if len(body) > maxOutputBytes {
		return "", errors.New("output too large")
	}
	if _, err := jsonschema.Decode([]byte(body)); err != nil {
		return "", fmt.Errorf("code block is not valid JSON: %v", err)
	}
	return body, nil
}

// codeBlocks returns the bodies of the ```json and bare fenced blocks in
// text; blocks with another info string are skipped. An unclosed block runs
// to the end.
func codeBlocks(text string) []string {
	var blocks []string
	var cur []string
	open, keep := false, false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			if open && keep {
				blocks = append(blocks, strings.Join(cur, "\n"))
			}
			if !open {
				info := strings.TrimSpace(strings.TrimLeft(t, "`"))
				keep = info == "" || info == "json"
			}
			cur = nil
			open = !open
			continue
		}
		if open && keep {
			cur = append(cur, line)
		}
	}
	if open && keep {
		blocks = append(blocks, strings.Join(cur, "\n"))
	}
	return blocks
}

type outputErrors struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type outputChecked struct {
	Round            int             `json:"round"`
	Valid            bool            `json:"valid"`
	Errors           []outputErrors  `json:"errors,omitempty"`
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"` // raw, so a valid null stays "null", not omitted
	SchemaHash       string          `json:"schema_hash"`
}

// outputCheckHook is the schema half of RunConfig.Check. The value is
// redacted before it is validated, logged and written, so the -o file always
// matches the schema and never holds a secret; the redactor never sees the
// serialized text, where a multi-line rule could swallow the JSON syntax.
func outputCheckHook(o *outputSpec, log core.EventLog, redact func(string) string, stderr io.Writer) func(ctx context.Context, round int, final string) core.CheckOutcome {
	return func(_ context.Context, round int, final string) core.CheckOutcome {
		ev := outputChecked{Round: round, SchemaHash: o.hash}
		var errs []string
		var value any
		redacted := false
		text, err := extractJSON(final)
		if err == nil {
			value, err = jsonschema.Decode([]byte(text))
		}
		if err != nil {
			errs = []string{err.Error()}
			ev.Errors = []outputErrors{{Path: "", Message: err.Error()}}
		} else {
			before, _ := json.Marshal(value)
			value = core.RedactValue(value, redact)
			after, _ := json.Marshal(value)
			redacted = !bytes.Equal(before, after)
			verrs := o.schema.Validate(value)
			for _, e := range verrs {
				errs = append(errs, e.String())
			}
			if len(verrs) > maxOutputErrors {
				verrs = verrs[:maxOutputErrors]
			}
			for _, e := range verrs {
				ev.Errors = append(ev.Errors, outputErrors{Path: e.Path, Message: e.Message})
			}
			if len(errs) == 0 {
				ev.Valid = true
				ev.StructuredOutput, _ = json.Marshal(value)
			}
		}
		if lerr := log.Append(core.EvOutputChecked, ev); lerr != nil {
			fmt.Fprintln(stderr, core.Sanitize(redact("jas: output_checked: "+lerr.Error())))
		}
		o.pending = nil
		if ev.Valid {
			o.pending = encodeOutput(value)
			return core.CheckOutcome{}
		}
		if round == 1 {
			fmt.Fprintln(stderr, core.SanitizeLine(redact(fmt.Sprintf(
				"jas: output did not match --output-schema (%d %s); one fix round if turns remain",
				len(errs), plural(len(errs))))))
		}
		return core.CheckOutcome{
			Fix:    outputFixMessage(errs, redacted),
			Failed: true,
			Reason: "output did not match --output-schema: " + errs[0],
		}
	}
}

// plainOutputHook stands in for the schema check under -o alone: it never
// fails, it only stashes the round's reply so composeChecks writes it once
// every other check passed.
func plainOutputHook(o *outputSpec, redact func(string) string) func(context.Context, int, string) core.CheckOutcome {
	return func(_ context.Context, _ int, final string) core.CheckOutcome {
		o.pending = []byte(redact(strings.TrimSpace(final)) + "\n")
		return core.CheckOutcome{}
	}
}

func plural(n int) string {
	if n == 1 {
		return "error"
	}
	return "errors"
}

// encodeOutput is the compact JSON encoding of a validated value, newline-terminated.
func encodeOutput(v any) []byte {
	b, _ := json.Marshal(v)
	return append(b, '\n')
}

func outputFixMessage(errs []string, redacted bool) string {
	var b strings.Builder
	b.WriteString("The final reply did not match the --output-schema:\n")
	for i, e := range errs {
		if i == maxOutputErrors {
			fmt.Fprintf(&b, "- and %d more\n", len(errs)-maxOutputErrors)
			break
		}
		b.WriteString("- " + e + "\n")
	}
	if redacted {
		b.WriteString("A value in the reply was redacted because it looked like a secret; the output must not contain secrets.\n")
	}
	b.WriteString("Please reply with only the JSON value, no prose before or after it.")
	return b.String()
}

const outputReminder = "After fixing, end with only the JSON value that matches the --output-schema, no prose before or after it."

// writeAbort is the run's end reason when writePending fails.
func (o *outputSpec) writeAbort(err error, redact func(string) string) string {
	return core.SanitizeLine(redact(fmt.Sprintf("could not write -o %s: %v", o.out, err)))
}

// writePending replaces o.out atomically with the stashed bytes, so a failed
// run never leaves a partial file. It does nothing without -o or a stash.
func (o *outputSpec) writePending() error {
	data := o.pending
	if o.out == "" || data == nil {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(o.out), ".jas-output-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	// CreateTemp makes 0600, like the event log, and the output may hold
	// project data; an existing file keeps its own mode, never widened.
	var perr error
	if info, err := os.Stat(o.out); err == nil {
		perr = os.Chmod(tmp.Name(), info.Mode().Perm())
	}
	if err := errors.Join(werr, cerr, perr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), o.out); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// composeChecks joins the scenario check and the output check (schema or
// plain) into one RunConfig.Check: one fix message and one exit-6 reason for
// both. The -o file is written only when every check of the round passed, so
// a scenario failure never leaves output beside a failing run. Without a
// scenario check the output check is wrapped alone, for the write.
func composeChecks(scenario, output func(context.Context, int, string) core.CheckOutcome, o *outputSpec, scenarioCmd string, redact func(string) string) func(context.Context, int, string) core.CheckOutcome {
	if output == nil {
		return scenario
	}
	return func(ctx context.Context, round int, final string) core.CheckOutcome {
		var fixes, reasons []string
		failed := false
		if scenario != nil {
			if r := scenario(ctx, round, final); r.Failed || r.Abort != "" {
				if r.Abort != "" {
					return r
				}
				failed = true
				fixes = append(fixes, r.Fix)
				reason := r.Reason
				if reason == "" {
					reason = "check failed after the fix round: " + scenarioCmd
				}
				reasons = append(reasons, reason)
			}
		}
		r := output(ctx, round, final)
		if r.Abort != "" {
			return r
		}
		if r.Failed {
			failed = true
			fixes = append(fixes, r.Fix)
			reasons = append(reasons, r.Reason)
		} else if failed && o.schema != nil {
			// The fix round's reply is validated again, and the scenario fix
			// message alone invites a prose answer that would fail it.
			fixes = append(fixes, outputReminder)
		}
		if failed {
			return core.CheckOutcome{Fix: strings.Join(fixes, "\n\n"), Failed: true, Reason: strings.Join(reasons, "; ")}
		}
		if err := o.writePending(); err != nil {
			return core.CheckOutcome{Abort: o.writeAbort(err, redact)}
		}
		return core.CheckOutcome{}
	}
}

package config

import (
	"errors"
	"fmt"

	"github.com/spf13/pflag"
)

// Hints shared by several removed spellings.
const (
	hintRowMismatch = "use --row-mismatch error|skip|pad"
	hintSaveInPlace = `use ".save --in-place" in a script: printf 'UPDATE ...;\n.save --in-place\n' | sqly FILE`
	hintSaveDir     = `use ".save DIR" in a script: printf 'UPDATE ...;\n.save DIR\n' | sqly FILE`
	hintSheet       = "every sheet is imported, as the table FILE_SHEET"
	hintProfile     = "write the checks as SQL with --sql"
	hintCompare     = "write the comparison as SQL with --sql"
	hintCache       = "run repeated queries in the shell or a --sql-file script, which import once"
)

// removedFlagHints maps each option v1.0.0 removed or renamed to the line that
// says what to use instead. The flag stays unknown and the exit code stays a
// usage error: an old script must still fail, and an alias would keep the old
// spelling alive. The hint tells a user running an old command line what to
// type now.
//
// Keys are the names pflag reports: the long name without dashes, or the
// single shorthand letter.
var removedFlagHints = map[string]string{
	"csv":      "use --output-format csv",
	"c":        "use --output-format csv",
	"tsv":      "use --output-format tsv",
	"t":        "use --output-format tsv",
	"ltsv":     "use --output-format ltsv",
	"l":        "use --output-format ltsv",
	"json":     "use --output-format json",
	"j":        "use --output-format json",
	"ndjson":   "use --output-format jsonl",
	"n":        "use --output-format jsonl",
	"excel":    "use --output-format excel with --output FILE.xlsx",
	"e":        "use --output-format excel with --output FILE.xlsx",
	"markdown": "use --output-format markdown",
	"m":        "use --output-format markdown",
	"parquet":  "use --output-format parquet with --output FILE.parquet",
	"p":        "use --output-format parquet with --output FILE.parquet",
	"vertical": "use --output-format vertical",

	"json-typed":   "use --output-format json, which keeps SQLite's types",
	"ndjson-typed": "use --output-format jsonl, which keeps SQLite's types",

	"stdin":       "use --stdin-format FORMAT",
	"stdin-name":  "use --stdin-table NAME",
	"import-mode": hintRowMismatch,
	"ragged-rows": hintRowMismatch,

	"save":          hintSaveInPlace,
	"save-in-place": hintSaveInPlace,
	"force":         hintSaveInPlace,
	"save-dir":      hintSaveDir,
	"save-tables":   hintSaveDir,

	"sheet": hintSheet,
	"S":     hintSheet,

	"i": "use --inspect",

	"profile":        hintProfile,
	"profile-format": hintProfile,
	"compare":        hintCompare,
	"compare-key":    hintCompare,
	"compare-tables": hintCompare,
	"compare-format": hintCompare,

	"cache":       hintCache,
	"cache-clear": hintCache,
}

// removedFlagError is pflag's unknown-flag error with one more line naming the
// replacement. It unwraps to the pflag error, so nothing that inspects the
// error changes.
type removedFlagError struct {
	err  error
	flag string
	hint string
}

func (e *removedFlagError) Error() string {
	return fmt.Sprintf("%s\n%s was removed in v1.0.0; %s", e.err.Error(), e.flag, e.hint)
}

func (e *removedFlagError) Unwrap() error { return e.err }

// withRemovedFlagHint adds the replacement line to an unknown-flag error for an
// option sqly used to have, and returns any other error unchanged.
func withRemovedFlagHint(err error) error {
	var notExist *pflag.NotExistError
	if !errors.As(err, &notExist) {
		return err
	}
	name := notExist.GetSpecifiedName()
	hint, ok := removedFlagHints[name]
	if !ok {
		return err
	}
	spelled := "--" + name
	if notExist.GetSpecifiedShortnames() != "" {
		spelled = "-" + name
	}
	return &removedFlagError{err: err, flag: spelled, hint: hint}
}

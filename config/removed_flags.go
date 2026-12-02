package config

import (
	"errors"
	"fmt"

	"github.com/spf13/pflag"
)

// removedFlagHints maps each option v1.0.0 removed or renamed to the line that
// says what to use instead. The flag stays unknown and the exit code stays a
// usage error: an old script must still fail, and an alias would keep the old
// spelling alive. The hint only shortens the trip from the failure to the fix,
// since the old spellings live on in shell history, scripts, and pages
// written for earlier versions.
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
	"import-mode": "use --row-mismatch error|skip|pad",
	"ragged-rows": "use --row-mismatch error|skip|pad",

	"save":          `use ".save --in-place" in a script: printf 'UPDATE ...;\n.save --in-place\n' | sqly FILE`,
	"save-in-place": `use ".save --in-place" in a script: printf 'UPDATE ...;\n.save --in-place\n' | sqly FILE`,
	"force":         `use ".save --in-place" in a script: printf 'UPDATE ...;\n.save --in-place\n' | sqly FILE`,
	"save-dir":      `use ".save DIR" in a script: printf 'UPDATE ...;\n.save DIR\n' | sqly FILE`,
	"save-tables":   `use ".save DIR" in a script: printf 'UPDATE ...;\n.save DIR\n' | sqly FILE`,

	"sheet": "every sheet is imported, as the table FILE_SHEET",
	"S":     "every sheet is imported, as the table FILE_SHEET",

	"i": "use --inspect",

	"profile":        "write the checks as SQL with --sql",
	"profile-format": "write the checks as SQL with --sql",
	"compare":        "write the comparison as SQL with --sql",
	"compare-key":    "write the comparison as SQL with --sql",
	"compare-tables": "write the comparison as SQL with --sql",
	"compare-format": "write the comparison as SQL with --sql",

	"cache":       "run repeated queries in the shell or a --sql-file script, which import once",
	"cache-clear": "run repeated queries in the shell or a --sql-file script, which import once",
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

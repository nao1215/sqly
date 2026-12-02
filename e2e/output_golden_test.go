//go:build smoke

package e2e

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// updateGolden rewrites the files under testdata/output_golden from the current
// binary instead of comparing against them:
//
//	go test -tags smoke ./e2e/ -run TestOutputGolden -update
var updateGolden = flag.Bool("update", false, "rewrite the output golden files")

// goldenItemsCSV is the input every output golden is rendered from. Each row
// carries one thing a format has to get right: a value with an embedded
// newline, one with double quotes, one with a comma, empty fields that load as
// NULL or as an empty string depending on the column's type, a tab, a negative
// REAL, and zero-padded codes that must stay text.
//
// It is written by the test rather than committed, so a checkout that converts
// line endings cannot change the bytes sqly reads.
const goldenItemsCSV = "id,name,note,score,code\n" +
	"1,Alice,\"first line\nsecond line\",9.5,007\n" +
	"2,\"Bob \"\"the builder\"\"\",plain,10,042\n" +
	"3,\"Carol, Jr.\",,,\n" +
	"4,Dave,\"tab\there\",-0.25,100\n"

// goldenQueries are the result shapes pinned for every format. rich has every
// awkward value plus a boolean expression, a NULL literal and an empty string,
// so the JSON formats show which SQLite type each one is. flat drops the note
// column, which TSV and LTSV cannot hold, so those two are pinned with data as
// well as with their refusal. empty has columns and no rows.
var goldenQueries = []struct {
	name  string
	query string
}{
	{"rich", "SELECT id, name, note, score, code, score > 9 AS high, NULL AS missing, '' AS blank FROM items ORDER BY id"},
	{"flat", "SELECT id, name, score, code, score > 9 AS high, NULL AS missing, '' AS blank FROM items ORDER BY id"},
	{"empty", "SELECT id, name, score FROM items WHERE id > 100"},
}

// goldenFormats are the formats sqly prints to stdout. excel and parquet only
// write files, so TestOutputGolden_FileFormats pins them by reading the file
// back.
var goldenFormats = []string{"table", "vertical", "csv", "tsv", "ltsv", "json", "jsonl", "markdown"}

// TestOutputGolden pins the exact bytes each output format writes for each
// query in goldenQueries, along with the exit code and stderr. A format that
// cannot represent a value (TSV and LTSV with a tab or newline) is pinned as
// that refusal: exit 4, nothing on stdout, and the message on stderr.
//
// The comparison is byte for byte, with no line-ending normalization, because
// a program reading sqly's output sees the bytes.
func TestOutputGolden(t *testing.T) {
	dir := t.TempDir()
	items := filepath.Join(dir, "items.csv")
	if err := os.WriteFile(items, []byte(goldenItemsCSV), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, q := range goldenQueries {
		for _, format := range goldenFormats {
			name := q.name + "_" + format
			t.Run(name, func(t *testing.T) {
				stdout, stderr, code := runIn(t, dir, "", "--output-format", format, "--sql", q.query, items)
				// One file per case keeps the three together. stdout comes last
				// and is written verbatim, so its bytes are the file's tail.
				record := "exit: " + strconv.Itoa(code) + "\n--- stderr\n" + stderr + "--- stdout\n" + stdout
				assertGolden(t, name+".golden", []byte(record))
			})
		}
	}
}

// TestOutputGolden_FileFormats pins excel and parquet by writing the rich
// result to a file and reading that file back as CSV. The files themselves
// hold timestamps and compression choices that are not part of the contract;
// what comes back out of them is.
func TestOutputGolden_FileFormats(t *testing.T) {
	dir := t.TempDir()
	items := filepath.Join(dir, "items.csv")
	if err := os.WriteFile(items, []byte(goldenItemsCSV), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ format, file, table string }{
		{"excel", "out.xlsx", "out_items"},
		{"parquet", "out.parquet", "out"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out := filepath.Join(dir, tc.file)
			stdout, stderr, code := runIn(t, dir, "", "--output-format", tc.format, "--output", out, "--sql", goldenQueries[0].query, items)
			if code != 0 || stdout != "" {
				t.Fatalf("write %s: exit %d, stdout %q, stderr %q", tc.file, code, stdout, stderr)
			}
			stdout, stderr, code = runIn(t, dir, "", "--output-format", "csv", "--sql", "SELECT * FROM "+tc.table, out)
			if code != 0 {
				t.Fatalf("read %s back: exit %d, stderr %q", tc.file, code, stderr)
			}
			assertGolden(t, "rich_"+tc.format+"_readback.golden", []byte(stdout))
		})
	}
}

// assertGolden compares got with testdata/output_golden/name byte for byte, or
// writes it there under -update.
func assertGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "output_golden", name)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) //nolint:gosec // a fixture path built from the test's own names
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update to create it)", path, err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s differs from the golden file\nwant: %q\ngot:  %q", path, want, got)
	}
}

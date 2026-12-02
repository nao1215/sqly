//go:build smoke

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removedFlag is one CLI option the v1.0.0 surface no longer has, whether it was
// deleted outright or renamed. The table below is the complete list, and it
// exists so a future change that reintroduces one of these names — by restoring a
// flag, or by adding a new flag that happens to reuse a freed shorthand — fails
// here instead of silently resurrecting a surface the release notes say is gone.
type removedFlag struct {
	// category groups the flags by the workflow they belonged to, so a failure
	// names the feature rather than just a string.
	category string
	// flag is the exact argument a user would type.
	flag string
	// value, when non-empty, is passed as a separate argument, so a flag that
	// took a value is exercised the way it used to be written.
	value string
	// replacement is what the extra line under the unknown-flag error has to
	// point at, so a user holding an old command line learns the new spelling
	// from the failure itself.
	replacement string
}

// removedFlags enumerates every option name the v1.0.0 surface dropped.
func removedFlags() []removedFlag {
	return []removedFlag{
		// Profile workflow.
		{category: "profile", flag: "--profile", replacement: "--sql"},
		{category: "profile", flag: "--profile-format", value: "json", replacement: "--sql"},
		{category: "profile", flag: "--profile-format", value: "text", replacement: "--sql"},

		// Compare workflow.
		{category: "compare", flag: "--compare", replacement: "--sql"},
		{category: "compare", flag: "--compare-key", value: "id", replacement: "--sql"},
		{category: "compare", flag: "--compare-tables", value: "a,b", replacement: "--sql"},
		{category: "compare", flag: "--compare-format", value: "json", replacement: "--sql"},
		{category: "compare", flag: "--compare-format", value: "text", replacement: "--sql"},

		// Typed JSON variants, replaced by type-preserving json/jsonl.
		{category: "typed-json", flag: "--json-typed", replacement: "--output-format json"},
		{category: "typed-json", flag: "--ndjson-typed", replacement: "--output-format jsonl"},

		// Long-form output aliases, replaced by --output-format.
		{category: "output-alias-long", flag: "--csv", replacement: "--output-format csv"},
		{category: "output-alias-long", flag: "--tsv", replacement: "--output-format tsv"},
		{category: "output-alias-long", flag: "--ltsv", replacement: "--output-format ltsv"},
		{category: "output-alias-long", flag: "--json", replacement: "--output-format json"},
		{category: "output-alias-long", flag: "--ndjson", replacement: "--output-format jsonl"},
		{category: "output-alias-long", flag: "--excel", replacement: "--output-format excel"},
		{category: "output-alias-long", flag: "--markdown", replacement: "--output-format markdown"},
		{category: "output-alias-long", flag: "--parquet", replacement: "--output-format parquet"},
		{category: "output-alias-long", flag: "--vertical", replacement: "--output-format vertical"},

		// Short-form output aliases. These matter more than the long forms: a
		// freed single letter is easy to reassign by accident, and the old
		// meaning would then apply silently to a user's muscle memory.
		{category: "output-alias-short", flag: "-c", replacement: "--output-format csv"},
		{category: "output-alias-short", flag: "-t", replacement: "--output-format tsv"},
		{category: "output-alias-short", flag: "-l", replacement: "--output-format ltsv"},
		{category: "output-alias-short", flag: "-j", replacement: "--output-format json"},
		{category: "output-alias-short", flag: "-n", replacement: "--output-format jsonl"},
		{category: "output-alias-short", flag: "-e", replacement: "--output-format excel"},
		{category: "output-alias-short", flag: "-m", replacement: "--output-format markdown"},
		{category: "output-alias-short", flag: "-p", replacement: "--output-format parquet"},

		// Names replaced for v1.0.0. Each old spelling misread as something else:
		// --stdin and --save look like booleans, --import-mode and --ragged-rows say
		// nothing a reader can act on, --stdin-name does not say what it names, and
		// --save-dir reads like a directory for query output.
		{category: "renamed-input", flag: "--stdin", value: "csv", replacement: "--stdin-format"},
		{category: "renamed-input", flag: "--stdin-name", value: "piped", replacement: "--stdin-table"},
		{category: "renamed-input", flag: "--import-mode", value: "skip", replacement: "--row-mismatch"},
		{category: "renamed-input", flag: "--ragged-rows", value: "skip", replacement: "--row-mismatch"},
		// Write-back is a shell command now, not a flag. Every spelling it ever had
		// as a flag has to fail: a flag that half-works would be worse than one
		// that never existed, because a script would not notice.
		{category: "removed-writeback", flag: "--save", replacement: ".save --in-place"},
		{category: "removed-writeback", flag: "--save-dir", value: "out", replacement: ".save DIR"},
		{category: "removed-writeback", flag: "--save-tables", value: "out", replacement: ".save DIR"},
		{category: "removed-writeback", flag: "--save-in-place", replacement: ".save --in-place"},
		{category: "removed-writeback", flag: "--force", replacement: ".save --in-place"},

		// --sheet selected one Excel worksheet. Every sheet is imported now, so the
		// table to query is the same either way and the flag only chose how much
		// work to do — with ambiguous meaning across several workbooks.
		{category: "removed-sheet", flag: "--sheet", value: "Sheet1", replacement: "FILE_SHEET"},

		// The import cache. It was an opt-in snapshot the user had to name, place,
		// and delete, and it silently did nothing for several kinds of input.
		{category: "removed-cache", flag: "--cache", value: "snap.cache", replacement: "--sql-file"},
		{category: "removed-cache", flag: "--cache-clear", replacement: "--sql-file"},

		// Shorthands dropped because their long forms are rare or dangerous to
		// mistype: -S sat one shift-key away from -s (--sql), so a typo turned a
		// query into an Excel sheet name, and -i reads as in-place everywhere else
		// in Unix.
		{category: "dropped-shorthand", flag: "-S", value: "Sheet1", replacement: "FILE_SHEET"},
		{category: "dropped-shorthand", flag: "-i", replacement: "--inspect"},
	}
}

// removedShellCommands are the dot-commands and dot-command arguments the
// v1.0.0 shell no longer has. Unlike a removed flag, a stale dot-command is only
// reachable from a session, so it needs its own run through the batch reader.
func removedShellCommands() []string {
	return []string{
		".import-mode skip",
		".ragged-rows skip",
		".compare a b",
		".profile",
	}
}

// TestRemovedSurface_ShellCommandsRejected checks that a dot-command the shell
// dropped fails the batch instead of being ignored. A batch script stops on a
// failed statement, so a command that silently did nothing would run the rest of
// the script under an assumption that never took effect.
func TestRemovedSurface_ShellCommandsRejected(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	for _, command := range removedShellCommands() {
		t.Run(command, func(t *testing.T) {
			stdout, stderr, code := run(t, command+"\nSELECT 1 AS n;\n", csv)
			if code == 0 {
				t.Errorf("exit code = 0 for %q, want non-zero; stdout = %q", command, stdout)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Errorf("stdout should stay empty, got %q", stdout)
			}
			if !strings.Contains(stderr, strings.Fields(command)[0]) {
				t.Errorf("stderr does not name the rejected command: %q", stderr)
			}
			if strings.Contains(stderr, "panic") {
				t.Errorf("sqly panicked: %q", stderr)
			}
		})
	}
}

// TestRemovedSurface_SaveForceArgumentRejected pins the one removed spelling
// that was not a flag: `.save --force` used to select the in-place write that is
// now `.save --in-place`. Taking it as a destination created a directory named
// "--force" and reported success, so the rejection is asserted together with the
// absence of that directory.
func TestRemovedSurface_SaveForceArgumentRejected(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "user.csv")
	if err := os.WriteFile(source, []byte("user_name,identifier\nbooker12,1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runIn(t, dir, "UPDATE user SET user_name = 'changed';\n.save --force\n", source)
	if code == 0 {
		t.Errorf("exit code = 0, want non-zero; stdout = %q", stdout)
	}
	if !strings.Contains(stderr, "--in-place") {
		t.Errorf("stderr should point at .save --in-place, got %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "--force")); err == nil {
		t.Error(`.save --force created a directory named "--force"`)
	}
}

// TestRemovedSurface_ValueNamesRejected pins the value names that were renamed
// rather than deleted. sqly calls newline-delimited JSON "jsonl" everywhere now
// — the file extension, --stdin-format, --output-format, and .mode — and the
// row-mismatch policy that fails the import is "error", not "stop". A value that
// half-works is worse than one that fails, so both old spellings must be
// rejected wherever they were once accepted.
func TestRemovedSurface_ValueNamesRejected(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	for _, args := range [][]string{
		{"--output-format", "ndjson", "--sql", "SELECT 1", csv},
		{"--stdin-format", "ndjson", "--sql", "SELECT 1"},
		{"--row-mismatch", "stop", "--sql", "SELECT 1", csv},
		{"--row-mismatch", "fill", "--sql", "SELECT 1", csv},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			stdout, stderr, code := run(t, "", args...)
			if code == 0 {
				t.Errorf("exit code = 0, want non-zero; stdout = %q", stdout)
			}
			if !strings.Contains(stderr, args[1]) {
				t.Errorf("stderr does not name the rejected value: %q", stderr)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Errorf("stdout should stay empty, got %q", stdout)
			}
		})
	}
}

// TestRemovedSurface_FlagsRejected runs the real binary once per deleted flag
// and asserts the four things that make a removal safe: a non-zero exit, an
// explanation on stderr that names the flag, nothing on stdout that a pipeline
// could mistake for data, and no panic.
func TestRemovedSurface_FlagsRejected(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	for _, rf := range removedFlags() {
		name := rf.category + "/" + rf.flag
		if rf.value != "" {
			name += "=" + rf.value
		}
		t.Run(name, func(t *testing.T) {
			args := []string{rf.flag}
			if rf.value != "" {
				args = append(args, rf.value)
			}
			args = append(args, "--sql", "SELECT 1", csv)

			stdout, stderr, code := run(t, "", args...)
			assertRejected(t, rf.flag, stdout, stderr, code)
			if code != 2 {
				t.Errorf("%s exit code = %d, want 2 (a usage error)", rf.flag, code)
			}
			lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("%s stderr = %q, want the unknown-flag line and one line naming the replacement", rf.flag, stderr)
			}
			if want := rf.flag + " was removed in v1.0.0; "; !strings.HasPrefix(lines[1], want) {
				t.Errorf("%s second stderr line = %q, want it to start with %q", rf.flag, lines[1], want)
			}
			if !strings.Contains(lines[1], rf.replacement) {
				t.Errorf("%s second stderr line = %q, want it to name %q", rf.flag, lines[1], rf.replacement)
			}
		})
	}
}

// TestRemovedSurface_UnknownFlagHasNoHint checks that only the flags sqly used
// to have get the extra line. A flag that never existed has nothing to point
// at, and a hint there would invent a history.
func TestRemovedSurface_UnknownFlagHasNoHint(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")
	stdout, stderr, code := run(t, "", "--no-such-flag", "--sql", "SELECT 1", csv)
	assertRejected(t, "--no-such-flag", stdout, stderr, code)
	if stderr != "unknown flag: --no-such-flag\n" {
		t.Errorf("stderr = %q, want only the unknown-flag line", stderr)
	}
}

// TestRemovedSurface_FlagPositionDoesNotMatter checks that a deleted flag is
// rejected wherever it appears. sqly parses interspersed, so a flag written
// after the file path must not be swallowed as a positional argument and
// reported as a missing file — an error that would send the user looking for a
// path problem that does not exist.
func TestRemovedSurface_FlagPositionDoesNotMatter(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	positions := map[string][]string{
		"before everything": {"--csv", "--sql", "SELECT 1", csv},
		"between flags":     {"--sql", "SELECT 1", "--csv", csv},
		"after the path":    {"--sql", "SELECT 1", csv, "--csv"},
		"last argument":     {csv, "--sql", "SELECT 1", "--csv"},
	}
	for name, args := range positions {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, code := run(t, "", args...)
			assertRejected(t, "--csv", stdout, stderr, code)
			if strings.Contains(strings.ToLower(stderr), "no such file") ||
				strings.Contains(strings.ToLower(stderr), "does not exist") {
				t.Errorf("a removed flag was misread as a path: stderr = %q", stderr)
			}
		})
	}
}

// TestRemovedSurface_ShellModesRejected covers the shell half of the removal.
// The typed JSON output modes were reachable as `.mode json-typed` as well as
// through a flag, so deleting only the flag would leave the feature alive for
// anyone who used the shell.
func TestRemovedSurface_ShellModesRejected(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	for _, mode := range []string{"json-typed", "ndjson-typed"} {
		t.Run(".mode "+mode, func(t *testing.T) {
			stdout, stderr, code := run(t, ".mode "+mode+"\nSELECT 1 AS n;\n", csv)
			if code == 0 {
				t.Fatalf(".mode %s exit code = 0, want non-zero (stdout=%q stderr=%q)", mode, stdout, stderr)
			}
			if !strings.Contains(stderr, "invalid output mode") {
				t.Errorf("stderr = %q, want it to reject the mode by name", stderr)
			}
			assertNoPanic(t, stdout, stderr)
			// The query after the rejected mode must not have produced output:
			// a partially applied session is worse than a rejected one.
			if strings.Contains(stdout, "1") {
				t.Errorf("stdout = %q, want no query output after a rejected mode", stdout)
			}
		})
	}
}

// TestRemovedSurface_RenamedImportModeValue pins the fill -> pad rename. The old
// value must fail rather than fall back to a default, because `fill` silently
// treated as `stop` would change which rows a script imports without saying so.
func TestRemovedSurface_RenamedImportModeValue(t *testing.T) {
	csv := filepath.Join("testdata", "user.csv")

	t.Run("--import-mode fill", func(t *testing.T) {
		stdout, stderr, code := run(t, "", "--row-mismatch", "fill", "--sql", "SELECT 1", csv)
		if code == 0 {
			t.Fatalf("--import-mode fill exit code = 0, want non-zero (stdout=%q)", stdout)
		}
		if !strings.Contains(stderr, "fill") {
			t.Errorf("stderr = %q, want it to name the rejected value", stderr)
		}
		assertNoPanic(t, stdout, stderr)
	})

	t.Run(".row-mismatch fill", func(t *testing.T) {
		stdout, stderr, code := run(t, ".row-mismatch fill\n", csv)
		if code == 0 {
			t.Fatalf(".row-mismatch fill exit code = 0, want non-zero (stdout=%q)", stdout)
		}
		assertNoPanic(t, stdout, stderr)
	})

	t.Run("pad is the replacement and works", func(t *testing.T) {
		_, stderr, code := run(t, "", "--row-mismatch", "pad", "--sql", "SELECT 1 AS n", "--output-format", "csv", csv)
		if code != 0 {
			t.Fatalf("--import-mode pad exit code = %d, want 0 (stderr=%q)", code, stderr)
		}
	})
}

// TestRemovedSurface_NotSuggestedByHelp checks that nothing still advertises the
// removed surface. Help text and the mode listing are where a user looks after a
// rejection, so a stale mention there sends them straight back to the flag that
// just failed.
func TestRemovedSurface_NotSuggestedByHelp(t *testing.T) {
	helpOut, _, code := run(t, "", "--help")
	if code != 0 {
		t.Fatalf("--help exit code = %d, want 0", code)
	}

	gone := []string{
		"--profile", "--compare", "--json-typed", "--ndjson-typed", "--cache-clear",
		"json-typed", "ndjson-typed", "compare-key", "compare-tables",
		"compare-format", "profile-format",
	}
	for _, token := range gone {
		if strings.Contains(helpOut, token) {
			t.Errorf("--help still advertises %q:\n%s", token, helpOut)
		}
	}
	// The long output aliases are gone too, but "--csv" as a substring would
	// also match nothing else, so check them with a word boundary of a space.
	for _, token := range []string{" --csv", " --tsv", " --ltsv", " --json ", " --ndjson", " --excel", " --markdown", " --parquet", " --vertical"} {
		if strings.Contains(helpOut, token) {
			t.Errorf("--help still advertises %q:\n%s", token, helpOut)
		}
	}
	if !strings.Contains(helpOut, "--output-format") {
		t.Errorf("--help does not document the replacement --output-format:\n%s", helpOut)
	}

	// The shell's own help must agree with the CLI help.
	csv := filepath.Join("testdata", "user.csv")
	shellHelp, _, code := run(t, ".help\n", csv)
	if code != 0 {
		t.Fatalf(".help exit code = %d, want 0", code)
	}

	// `.mode` with no argument prints the mode listing and fails the batch, so
	// both streams are inspected and the non-zero exit is expected.
	modeOut, modeErr, _ := run(t, ".mode\n", csv)
	combined := shellHelp + modeOut + modeErr
	for _, token := range []string{"json-typed", "ndjson-typed", ".compare", ".profile"} {
		if strings.Contains(combined, token) {
			t.Errorf(".help/.mode still advertises %q:\n%s", token, combined)
		}
	}
	// The listing must still be there — an empty one would pass the checks above
	// for the wrong reason.
	if !strings.Contains(combined, "jsonl") {
		t.Errorf(".mode listing did not print the surviving modes:\n%s", combined)
	}
}

// TestRemovedSurface_NoSubcommandsResurrected checks the neighbouring shape
// change: sqly is flag-driven, so a word that looks like a subcommand must be
// rejected with a pointer to the flag, not treated as a file path.
func TestRemovedSurface_NoSubcommandsResurrected(t *testing.T) {
	for _, word := range []string{"profile", "compare", "help", "version"} {
		t.Run(word, func(t *testing.T) {
			stdout, stderr, code := run(t, "", word)
			if code == 0 {
				t.Fatalf("positional %q exit code = 0, want non-zero (stdout=%q)", word, stdout)
			}
			assertNoPanic(t, stdout, stderr)
			if stdout != "" {
				t.Errorf("stdout = %q, want the diagnostic on stderr only", stdout)
			}
		})
	}
}

// assertRejected is the shared contract for a removed flag: a non-zero exit, a
// stderr message naming the flag, an empty stdout, and no panic.
func assertRejected(t *testing.T, flag, stdout, stderr string, code int) {
	t.Helper()

	if code == 0 {
		t.Fatalf("%s exit code = 0, want non-zero (stdout=%q stderr=%q)", flag, stdout, stderr)
	}
	if stdout != "" {
		t.Errorf("%s wrote to stdout: %q; a rejected run must keep stdout clean for pipelines", flag, stdout)
	}
	if stderr == "" {
		t.Fatalf("%s exited %d with no explanation on stderr", flag, code)
	}
	lower := strings.ToLower(stderr)
	if !strings.Contains(lower, "unknown flag") && !strings.Contains(lower, "unknown shorthand") {
		t.Errorf("%s stderr = %q, want it to say the flag is unknown", flag, stderr)
	}
	trimmed := strings.TrimLeft(flag, "-")
	if !strings.Contains(stderr, trimmed) {
		t.Errorf("%s stderr = %q, want it to name the offending flag", flag, stderr)
	}
	assertNoPanic(t, stdout, stderr)
}

// assertNoPanic fails when either stream carries a Go panic or stack trace. A
// rejected flag is a user error, and a user error must not read like a crash.
func assertNoPanic(t *testing.T, stdout, stderr string) {
	t.Helper()
	for name, stream := range map[string]string{"stdout": stdout, "stderr": stderr} {
		for _, marker := range []string{"panic:", "goroutine ", "runtime error:", ".go:"} {
			if strings.Contains(stream, marker) {
				t.Errorf("%s contains %q, which looks like a crash rather than a diagnostic:\n%s", name, marker, stream)
			}
		}
	}
}

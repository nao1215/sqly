package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/nao1215/sqly/config"
	"github.com/nao1215/sqly/shell"
	"github.com/nao1215/sqly/testutil"
)

func TestMain(m *testing.M) {
	config.InitSQLite3()
	os.Exit(m.Run())
}

func Test_run(t *testing.T) {
	t.Run("show version message", func(t *testing.T) {
		args := []string{"sqly", "--version"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "version.golden", got)
	})

	t.Run("SELECT * FROM actor ORDER BY actor ASC LIMIT 5, print ascii table", func(t *testing.T) {
		args := []string{"sqly", "--sql", "SELECT actor, printf('%.2f', total_gross) as total_gross, number_of_movies, printf('%.2f', average_per_movie) as average_per_movie, best_movie, printf('%.2f', gross) as gross FROM actor ORDER BY actor ASC LIMIT 5", "testdata/actor.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "select_asc_limit5_table.golden", got)
	})

	t.Run("sqly --output-format csv --sql 'SELECT user_name, position FROM user INNER JOIN identifier ON user.identifier = identifier.id' testdata/user.csv testdata/identifier.csv", func(t *testing.T) {
		args := []string{"sqly", "--output-format", "csv", "--sql", "SELECT user_name, position FROM user INNER JOIN identifier ON user.identifier = identifier.id", "testdata/user.csv", "testdata/identifier.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "select_inner_join_csv.golden", got)
	})

	t.Run("sqly --output-format tsv --sql 'SELECT * FROM user' testdata/user.csv", func(t *testing.T) {
		args := []string{"sqly", "--output-format", "tsv", "--sql", "SELECT * FROM user", "testdata/user.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "select_tsv.golden", got)
	})

	t.Run("sqly --output-format ltsv --sql 'SELECT * FROM user' testdata/user.csv", func(t *testing.T) {
		args := []string{"sqly", "--output-format", "ltsv", "--sql", "SELECT * FROM user", "testdata/user.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "select_ltsv.golden", got)
	})

	t.Run("import excel, output csv", func(t *testing.T) {
		args := []string{"sqly", "--sql", "SELECT * FROM sample_test_sheet", "--output-format", "csv", "testdata/sample.xlsx"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "excel_to_csv.golden", got)
	})

	t.Run("--sql-file runs a multiline query loaded from a file", func(t *testing.T) {
		sqlPath := filepath.Join(t.TempDir(), "query.sql")
		query := "-- top actor by name\nSELECT actor\nFROM actor\nORDER BY actor ASC\nLIMIT 1;\n"
		if err := os.WriteFile(sqlPath, []byte(query), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"sqly", "--output-format", "csv", "--sql-file", sqlPath, "testdata/actor.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "sql_file_multiline.golden", got)
	})

	t.Run("Treat numbers as numeric types; support numerical sorting", func(t *testing.T) {
		// SELECT * FROM numeric ORDER BY id
		// [Previously Result]
		// id,name
		// 1,John
		// 11,Ringo
		// 12,Billy
		// 2,Paul
		// 3,George
		//
		// [Current Result]
		// id,name
		// 1,John
		// 2,Paul
		// 3,George
		// 11,Ringo
		// 12,Billy

		args := []string{"sqly", "--sql", "SELECT * FROM numeric ORDER BY id", "--output-format", "csv", "testdata/numeric.csv"}
		got := getStdoutForRunFunc(t, run, args)
		assertMainFixture(t, "numeric.golden", got)
	})
}

// TestRunSucceedsQuietly checks the exit code and the stderr of a statement
// that succeeds: 0 and nothing written, so a script can tell a warning from a
// clean run by stderr alone.
func TestRunSucceedsQuietly(t *testing.T) {
	var code int
	got := getStderrForRunFunc(t, func(args []string, stdout, stderr io.Writer) int {
		code = run(args, stdout, stderr)
		return code
	}, []string{"sqly", "--sql", "SELECT 1", "--output-format", "csv", "testdata/user.csv"})
	if code != shell.ExitOK {
		t.Errorf("run() = %d, want %d", code, shell.ExitOK)
	}
	if len(got) != 0 {
		t.Errorf("stderr = %q, want nothing", got)
	}
}

func Test_runErrPatern(t *testing.T) {
	t.Run("empty argument is a usage error", func(t *testing.T) {
		got := run([]string{}, io.Discard, io.Discard)
		if got != shell.ExitUsage {
			t.Errorf("mismatch got=%d, want=%d", got, shell.ExitUsage)
		}
	})

	t.Run("an unknown flag is a usage error", func(t *testing.T) {
		got := run([]string{"sqly", "--no-such-flag"}, io.Discard, io.Discard)
		if got != shell.ExitUsage {
			t.Errorf("mismatch got=%d, want=%d", got, shell.ExitUsage)
		}
	})

	t.Run("a csv file that does not exist is an input error", func(t *testing.T) {
		got := run([]string{"sqly", "not_exist.csv"}, io.Discard, io.Discard)
		if got != shell.ExitInput {
			t.Errorf("mismatch got=%d, want=%d", got, shell.ExitInput)
		}
	})

	t.Run("an output destination whose parent is missing is an output error", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "no-such-dir", "out.csv")
		got := run([]string{"sqly", "--sql", "SELECT 1", "--output", dest, "testdata/actor.csv"}, io.Discard, io.Discard)
		if got != shell.ExitOutput {
			t.Errorf("mismatch got=%d, want=%d", got, shell.ExitOutput)
		}
	})

	t.Run("a failing query is the general failure code", func(t *testing.T) {
		got := run([]string{"sqly", "--sql", "SELECT * FROM no_such_table", "testdata/actor.csv"}, io.Discard, io.Discard)
		if got != shell.ExitFailure {
			t.Errorf("mismatch got=%d, want=%d", got, shell.ExitFailure)
		}
	})

	t.Run("invalid flag is reported as a CLI error, not a shell initialization failure", func(t *testing.T) {
		stderr := getStderrForRunFunc(t, run, []string{"sqly", "--no-such-flag"})

		if bytes.Contains(stderr, []byte("failed to initialize sqly shell")) {
			t.Errorf("an invalid flag must not be labeled a shell init failure: %s", stderr)
		}
		if !bytes.Contains(stderr, []byte("unknown flag")) {
			t.Errorf("stderr should explain the invalid flag: %s", stderr)
		}
	})
}

func Test_startupErrorMessage(t *testing.T) {
	t.Parallel()

	t.Run("a CLI argument error is printed verbatim, without the shell-start prefix", func(t *testing.T) {
		t.Parallel()
		_, argErr := config.NewArg([]string{"sqly", "--no-such-flag"})
		if argErr == nil {
			t.Fatal("expected NewArg to reject --no-such-flag")
		}

		got := startupErrorMessage(argErr)
		if got != argErr.Error() {
			t.Errorf("CLI error should be printed verbatim: got=%q, want=%q", got, argErr.Error())
		}
	})

	t.Run("a genuine shell-start failure keeps the shell initialization prefix", func(t *testing.T) {
		t.Parallel()
		got := startupErrorMessage(errors.New("history file open failed"))
		want := "failed to initialize sqly shell: history file open failed"
		if got != want {
			t.Errorf("mismatch got=%q, want=%q", got, want)
		}
	})
}

// TestSignalTrap covers the record that decides the exit code. The signal it
// keeps is the only thing left by the time the run unwinds that says which one
// arrived, so a trap that forgets it, or that lets a later signal overwrite the
// first, would report Ctrl-C and a service manager's SIGTERM as the same run.
func TestSignalTrap(t *testing.T) {
	t.Parallel()

	t.Run("a run nothing signaled has no signal to report", func(t *testing.T) {
		t.Parallel()
		trap := &signalTrap{}
		if got := trap.signal(); got != nil {
			t.Errorf("an untouched trap reports %v, want nil", got)
		}
	})

	t.Run("the first signal decides, and a second does not renumber it", func(t *testing.T) {
		t.Parallel()
		trap := &signalTrap{}
		trap.record(os.Interrupt)
		trap.record(syscall.SIGTERM)

		if got := trap.signal(); got != os.Interrupt {
			t.Errorf("trap reports %v, want the first signal %v", got, os.Interrupt)
		}
		if got := shell.ExitCodeForSignal(trap.signal()); got != shell.ExitInterrupt {
			t.Errorf("exit code = %d, want %d", got, shell.ExitInterrupt)
		}
	})

	t.Run("a SIGTERM is reported as the termination code", func(t *testing.T) {
		t.Parallel()
		trap := &signalTrap{}
		trap.record(syscall.SIGTERM)
		if got := shell.ExitCodeForSignal(trap.signal()); got != shell.ExitTerminated {
			t.Errorf("exit code = %d, want %d", got, shell.ExitTerminated)
		}
	})
}

// runFunc is the shape of run: a command line and the two writers it prints to.
type runFunc func(args []string, stdout, stderr io.Writer) int

// getStdoutForRunFunc runs f with stdout going to a buffer and returns what was
// written there.
func getStdoutForRunFunc(t *testing.T, f runFunc, list []string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	f(list, &buffer, io.Discard)
	return buffer.Bytes()
}

// getStderrForRunFunc is getStdoutForRunFunc for stderr.
func getStderrForRunFunc(t *testing.T, f runFunc, list []string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	f(list, io.Discard, &buffer)
	return buffer.Bytes()
}

func assertMainFixture(t *testing.T, name string, got []byte) {
	t.Helper()
	testutil.AssertFileEquals(t, filepath.Join("testdata", "golden", name), got)
}

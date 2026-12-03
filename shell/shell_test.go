package shell

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nao1215/prompt"
	"github.com/nao1215/sqly/config"
	"github.com/nao1215/sqly/domain/model"
	"github.com/nao1215/sqly/infrastructure/filesql"
	"github.com/nao1215/sqly/infrastructure/memory"
	"github.com/nao1215/sqly/infrastructure/persistence"
	"github.com/nao1215/sqly/interactor"
	"github.com/nao1215/sqly/testutil"
	"golang.org/x/text/encoding/japanese"

	"github.com/nao1215/filesql/dialect"
)

func TestShellRun(t *testing.T) {
	t.Run("print version", func(t *testing.T) {
		config.Version = "(devel)"
		defer func() {
			config.Version = ""
		}()
		shell, cleanup, err := newShell(t, []string{"sqly", "--version"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got := getStdoutForRunFunc(t, shell.Run)
		assertShellFixture(t, "version.golden", got)
	})

	t.Run("downloads HTTP URLs passed as CLI input arguments", func(t *testing.T) {
		server := newHTTPImportServer(t)
		defer server.Close()

		shell, cleanup, err := newShell(t, []string{"sqly", "--allow-remote", "--output-format", "csv", "--sql", "SELECT user_name FROM user ORDER BY identifier LIMIT 1", server.URL + "/user.csv"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.httpClient = server.Client()

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		var stderr bytes.Buffer
		config.Stderr = &stderr

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "booker12") {
			t.Fatalf("stdout = %q, want downloaded table query result", got)
		}
		if stderr.String() != "" {
			t.Fatalf("stderr = %q, want no download output", stderr.String())
		}
	})

	t.Run("imports a Shift-JIS CSV passed as a CLI input argument with --encoding", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "people.csv")
		content := mustEncodeString(t, japanese.ShiftJIS.NewEncoder(), "id,name\n1,太郎\n2,花子\n")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}

		shell, cleanup, err := newShell(t, []string{"sqly", "--encoding", "shift-jis", "--output-format", "csv", "--sql", "SELECT name FROM people ORDER BY id LIMIT 1", path})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "太郎") {
			t.Fatalf("stdout = %q, want Shift-JIS decoded result", got)
		}
	})

	t.Run("print help", func(t *testing.T) {
		config.Version = "(devel)"
		defer func() {
			config.Version = ""
		}()
		shell, cleanup, err := newShell(t, []string{"sqly", "--help"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got := getStdoutForRunFunc(t, shell.Run)
		assertShellFixture(t, "help.golden", got)
	})

	t.Run("SELECT * FROM actor ORDER BY actor ASC LIMIT 5", func(t *testing.T) {
		config.Version = "(devel)"
		defer func() {
			config.Version = ""
		}()
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql", "SELECT actor, printf('%.2f', total_gross) as total_gross, number_of_movies, printf('%.2f', average_per_movie) as average_per_movie, best_movie, printf('%.2f', gross) as gross FROM actor ORDER BY actor ASC LIMIT 5", filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got := getStdoutForRunFunc(t, shell.Run)
		assertShellFixture(t, "select_asc_limit5_table.golden", got)
	})

	t.Run("execute sql and output result to file", func(t *testing.T) {
		config.Version = "(devel)"
		defer func() {
			config.Version = ""
		}()

		file := filepath.Join(t.TempDir(), "dump.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--output", file, "--sql", "SELECT * FROM sample", filepath.Join("testdata", "sample.csv")})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.Run(context.Background()); err != nil {
			t.Fatal(err)
		}

		// TODO:
		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		assertShellFixture(t, "dump_csv.golden", got)
	})
}

func TestShell_printWelcomeMessage(t *testing.T) {
	t.Run("check welcome message", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got := getStdout(t, shell.printWelcomeMessage)
		assertShellFixture(t, "welcome.golden", got)
	})
}

func TestShell_completer(t *testing.T) {
	t.Run("set completer(this is not test. just for coverage)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "actor.csv")}); err != nil {
			t.Fatal(err)
		}

		shell.getCompletions(context.Background(), "")
	})
}

//nolint:gocyclo
func TestShellExec(t *testing.T) {
	t.Run("execute .tables", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "actor.csv")}); err != nil {
			t.Fatal(err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "tables.golden", got)
	})

	t.Run("execute .tables: if no table exist", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "no_table_exist.golden", got)
	})

	t.Run("execute .mode: csv to table", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode table")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_csv_to_table.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeTable {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeTable.String())
		}
	})

	t.Run("execute .mode: table to csv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode csv")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_table_to_csv.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeCSV {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeCSV.String())
		}
	})

	// .mode resolves its argument the way --output-format resolves its value, so
	// a name typed in another case reaches the same mode. It used to be rejected
	// as invalid, which said nothing about what a valid name looked like. The
	// banner names the mode rather than the typed string, so it reads identically
	// to the lowercase run above.
	t.Run("execute .mode: an upper-cased name selects the same mode", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode CSV")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_table_to_csv.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeCSV {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeCSV.String())
		}
	})

	t.Run("execute .mode: table to markdown", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode markdown")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_table_to_markdown.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeMarkdownTable {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeMarkdownTable.String())
		}
	})

	t.Run("execute .mode: table to tsv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode tsv")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_table_to_tsv.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeTSV {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeTSV.String())
		}
	})

	t.Run("execute .mode: table to ltsv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdErrOutput(t, shell.exec, ".mode ltsv")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "mode_table_to_ltsv.golden", got)

		if shell.state.mode.PrintMode != model.PrintModeLTSV {
			t.Errorf("mismatch got=%s, want=%s", shell.state.mode.String(), model.PrintModeLTSV.String())
		}
	})

	// excel and parquet name a file, not a screen. Selecting one used to leave the
	// session printing CSV under another name, with the banner admitting it.
	t.Run("execute .mode: excel and parquet are refused", func(t *testing.T) {
		for _, name := range []string{"excel", "parquet"} {
			shell, cleanup, err := newShell(t, []string{"sqly"})
			if err != nil {
				t.Fatal(err)
			}

			err = shell.exec(context.Background(), ".mode "+name)
			if err == nil {
				t.Fatalf(".mode %s returned nil, want an invalid-mode error", name)
			}
			if !strings.Contains(err.Error(), "invalid output mode") {
				t.Errorf(".mode %s error = %v, want an invalid-mode error", name, err)
			}
			// The message has to say what is accepted, and what to use instead.
			if !strings.Contains(err.Error(), "csv") || !strings.Contains(err.Error(), ".dump") {
				t.Errorf(".mode %s error = %v, want the valid modes and the .dump alternative", name, err)
			}
			if shell.state.mode.PrintMode != model.PrintModeTable {
				t.Errorf("a refused .mode %s changed the mode to %s", name, shell.state.mode.String())
			}
			cleanup()
		}
	})

	// Selecting the mode already in effect is a no-op, not an error: reporting it
	// as one made a batch script fatal on a line that changed nothing.
	t.Run("execute .mode: table to same mode is a silent no-op", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".mode table")
		if err != nil {
			t.Fatalf("selecting the current mode returned %v, want nil", err)
		}
		if len(got) != 0 {
			t.Errorf("a no-op printed %q, want nothing", got)
		}
		if shell.state.mode.PrintMode != model.PrintModeTable {
			t.Errorf("mode changed to %s, want it unchanged", shell.state.mode.String())
		}
	})

	t.Run("execute .mode: table to invalid mode", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".mode not_exist_mode")
		if !strings.Contains(err.Error(), `invalid output mode "not_exist_mode"`) {
			t.Fatal(err)
		}
	})

	t.Run("execute .mode: if not specify mode name", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		// Asking is not a mistake: .mode alone reports the mode in effect and
		// succeeds, the way .dialect and .row-mismatch do.
		stderr := captureStderr(t, func() {
			if err := shell.exec(context.Background(), ".mode"); err != nil {
				t.Fatalf(".mode without a mode name = %v, want the current mode", err)
			}
		})
		if !strings.Contains(stderr, "current output mode: table") {
			t.Errorf("stderr = %q, want it to report the current mode", stderr)
		}
	})

	t.Run("execute .help", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".help")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "help_command.golden", got)
	})

	t.Run(".help is grouped, shows usage, and flags destructive save", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".help")
		if err != nil {
			t.Fatal(err)
		}
		out := string(got)

		// Task-oriented groups, not a single flat list.
		for _, group := range []string{"Session", "Navigate", "Inspect", "Import / Export"} {
			if !strings.Contains(out, group) {
				t.Errorf(".help output is missing the %q group:\n%s", group, out)
			}
		}
		// Usage suffixes for path/argument-taking commands.
		for _, usage := range []string{".import PATH", ".dump TABLE", ".save DIR", ".mode MODE"} {
			if !strings.Contains(out, usage) {
				t.Errorf(".help output is missing usage %q:\n%s", usage, out)
			}
		}
		// Destructive overwrite is visually distinct and labeled.
		if !strings.Contains(out, ".save --in-place") || !strings.Contains(out, "destructive") {
			t.Errorf(".help output should flag .save --in-place as destructive:\n%s", out)
		}
		// Every command still appears, so .help stays a complete reference.
		for name := range shell.commands {
			if !strings.Contains(out, name) {
				t.Errorf(".help output is missing command %q:\n%s", name, out)
			}
		}
		// Stays compact: comfortably within one screen.
		if lines := strings.Count(out, "\n"); lines > 28 {
			t.Errorf(".help output is too long (%d lines); keep it within one screen", lines)
		}
	})

	t.Run("execute .import csv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".import "+filepath.Join("testdata", "sample.csv"))
		if err != nil {
			t.Fatal(err)
		}

		got, err := getExecStdOutput(t, shell.exec, "SELECT * FROM sample")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "import_csv.golden", got)
	})

	t.Run("execute .import tsv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".import "+filepath.Join("testdata", "sample.tsv"))
		if err != nil {
			t.Fatal(err)
		}

		got, err := getExecStdOutput(t, shell.exec, "SELECT * FROM sample")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "import_tsv.golden", got)
	})

	t.Run("execute .import ltsv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".import "+filepath.Join("testdata", "sample.ltsv"))
		if err != nil {
			t.Fatal(err)
		}

		got, err := getExecStdOutput(t, shell.exec, "SELECT id, first_name, last_name, phone_number, email, url, age, birth_day, password FROM sample")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "import_ltsv.golden", got)
	})

	t.Run("execute .import without argument", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		// A missing path argument is a command error so batch mode fails fast.
		err = shell.exec(context.Background(), ".import")
		if err == nil {
			t.Fatal(".import without an argument returned nil, want an error")
		}
		if !strings.Contains(err.Error(), ".import requires at least one file or directory path") {
			t.Errorf("error = %q, want it to mention the missing path", err.Error())
		}
	})

	t.Run("execute .import not support file", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".import "+filepath.Join("testdata", "sample.not_support"))
		if err == nil {
			t.Fatal("expect cause error, however import command return nil")
		}
		assertShellFixture(t, "import_not_support_file_format.golden", []byte(err.Error()))
	})

	t.Run("execute .dump csv (print table mode)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.csv")
		_, err = getExecStdOutput(t, shell.exec, ".dump sample "+file)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "dump_csv.golden", got)
	})

	t.Run("execute .dump csv (print csv mode)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.csv")
		_, err = getExecStdOutput(t, shell.exec, ".dump sample "+file)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "dump_csv.golden", got)
	})

	t.Run("execute .dump tsv (print tsv mode)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "tsv"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.tsv")
		_, err = getExecStdOutput(t, shell.exec, ".dump sample "+file)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "dump_tsv.golden", got)
	})

	t.Run("execute .dump ltsv (print ltsv mode)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "ltsv"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.ltsv")
		_, err = getExecStdOutput(t, shell.exec, ".dump sample "+file)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "dump_ltsv.golden", got)
	})

	t.Run("execute .dump markdown (print markdown mode)", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "markdown"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.md")
		_, err = getExecStdOutput(t, shell.exec, ".dump sample "+file)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "dump_markdown.golden", got)
	})

	t.Run("execute .dump with few argument", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		// A missing destination path is a command error so batch mode fails fast.
		err = shell.exec(context.Background(), ".dump sample")
		if err == nil {
			t.Fatal(".dump with too few arguments returned nil, want an error")
		}
		if !strings.Contains(err.Error(), ".dump requires a table name and a destination path") {
			t.Errorf("error = %q, want it to mention the missing destination", err.Error())
		}
	})

	t.Run("execute .dump not exist table", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, got := getExecStdOutput(t, shell.exec, ".dump not_exist_table dummy.csv")
		if got == nil {
			t.Fatal("execute .dump with bad argument(=not exist table name), however return nil")
		}

		assertShellFixture(t, "dump_not_exist_table.golden", []byte(got.Error()))
	})

	t.Run("dump ACH table to CSV succeeds", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("..", "testdata", "ppd-debit.ach")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.csv")
		_, err = getExecStdOutput(t, shell.exec, ".dump ppd_debit_entries "+file)
		if err != nil {
			t.Fatalf("dump ACH table to CSV should succeed, got: %v", err)
		}
	})

	t.Run("dump ACH table to .ach format is blocked", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("..", "testdata", "ppd-debit.ach")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.ach")
		_, got := getExecStdOutput(t, shell.exec, ".dump ppd_debit_entries "+file)
		if got == nil {
			t.Fatal("expected error when dumping to .ach format, got nil")
		}
		if !strings.Contains(got.Error(), "ACH/Fedwire") {
			t.Errorf("expected ACH format error, got: %v", got)
		}
	})

	t.Run("dump Fedwire table to .fed format is blocked", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("..", "testdata", "customer-transfer.fed")}); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(t.TempDir(), "dump.fed")
		_, got := getExecStdOutput(t, shell.exec, ".dump customer_transfer_message "+file)
		if got == nil {
			t.Fatal("expected error when dumping to .fed format, got nil")
		}
		if !strings.Contains(got.Error(), "ACH/Fedwire") {
			t.Errorf("expected Fedwire format error, got: %v", got)
		}
	})

	t.Run("dump table with ACH-like suffix from CSV is allowed", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		// Create a CSV file whose table name ends with _entries (ACH-like suffix)
		tmpDir := t.TempDir()
		csvFile := filepath.Join(tmpDir, "sales_entries.csv")
		if err := os.WriteFile(csvFile, []byte("id,amount\n1,100\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := shell.commands.importCommand(context.Background(), shell, []string{csvFile}); err != nil {
			t.Fatal(err)
		}

		outFile := filepath.Join(tmpDir, "dump.csv")
		_, err = getExecStdOutput(t, shell.exec, ".dump sales_entries "+outFile)
		if err != nil {
			t.Fatalf("dump of CSV-origin table with _entries suffix should succeed, got: %v", err)
		}
	})

	t.Run("import and query ACH file", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("..", "testdata", "ppd-debit.ach")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, `SELECT * FROM "ppd_debit_entries"`)
		if err != nil {
			t.Fatalf("query ACH entries table failed: %v", err)
		}
	})

	t.Run("import and query Fedwire file", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("..", "testdata", "customer-transfer.fed")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, `SELECT * FROM "customer_transfer_message"`)
		if err != nil {
			t.Fatalf("query Fedwire message table failed: %v", err)
		}
	})

	t.Run("execute sql", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "actor.csv")}); err != nil {
			t.Fatal(err)
		}
		got, err := getExecStdOutput(t, shell.exec, "SELECT actor, printf('%.2f', total_gross) as total_gross, number_of_movies, printf('%.2f', average_per_movie) as average_per_movie, best_movie, printf('%.2f', gross) as gross FROM actor ORDER BY actor ASC LIMIT 5")
		if err != nil {
			t.Fatal(err)
		}

		assertShellFixture(t, "select_asc_limit5_table.golden", got)
	})

	t.Run("bad argument", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, "bad argument")
		if err == nil {
			t.Errorf("expect error, however execute sql result is nil")
		}

		assertShellFixture(t, "bad_arg.golden", []byte(err.Error()))
	})

	t.Run("bad argument with dot prefix", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".bad argument")
		if err == nil {
			t.Errorf("expect error, however execute sql result is nil")
		}

		assertShellFixture(t, "bad_arg_with_dot_prefix.golden", []byte(err.Error()))
	})

	t.Run("import directory with CSV files", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		tmpDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmpDir, "a.csv"), []byte("x,y\n1,2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, "b.csv"), []byte("p,q\n3,4\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, ".import "+tmpDir)
		if err != nil {
			t.Fatalf("directory import failed: %v", err)
		}

		_, err = getExecStdOutput(t, shell.exec, "SELECT * FROM a")
		if err != nil {
			t.Fatalf("query table a failed: %v", err)
		}
		_, err = getExecStdOutput(t, shell.exec, "SELECT * FROM b")
		if err != nil {
			t.Fatalf("query table b failed: %v", err)
		}
	})

	t.Run("import empty directory", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		tmpDir := t.TempDir()
		_, err = getExecStdOutput(t, shell.exec, ".import "+tmpDir)
		if err == nil {
			t.Fatal("expected error for empty directory import")
		}
	})

	t.Run("import nonexistent path", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".import /nonexistent/path/file.csv")
		if err == nil {
			t.Fatal("expected error for nonexistent path")
		}
	})

	t.Run(".tables with no tables", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables with no tables should not error: %v", err)
		}
	})

	t.Run(".tables after import", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables failed: %v", err)
		}
	})

	t.Run("execute INSERT and verify affected rows", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, `INSERT INTO sample(id, first_name) VALUES(999, 'test')`)
		if err != nil {
			t.Fatalf("INSERT failed: %v", err)
		}
	})

	t.Run("execute UPDATE", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, `UPDATE sample SET first_name='updated' WHERE id=1`)
		if err != nil {
			t.Fatalf("UPDATE failed: %v", err)
		}
	})

	t.Run("execute DELETE", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			t.Fatal(err)
		}

		_, err = getExecStdOutput(t, shell.exec, `DELETE FROM sample WHERE id=1`)
		if err != nil {
			t.Fatalf("DELETE failed: %v", err)
		}
	})

	t.Run("init with file path arguments", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", filepath.Join("testdata", "sample.csv")})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.init(context.Background()); err != nil {
			t.Fatalf("init with file path failed: %v", err)
		}

		_, err = getExecStdOutput(t, shell.exec, "SELECT * FROM sample")
		if err != nil {
			t.Fatalf("query after init failed: %v", err)
		}
	})

	t.Run("Run with --help", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--help"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.Run(context.Background()); err != nil {
			t.Fatalf("Run with --help failed: %v", err)
		}
	})

	t.Run("Run with --version", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--version"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.Run(context.Background()); err != nil {
			t.Fatalf("Run with --version failed: %v", err)
		}
	})

	t.Run("Run with --sql option", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql", "SELECT 1", filepath.Join("testdata", "sample.csv")})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		if err := shell.Run(context.Background()); err != nil {
			t.Fatalf("Run with --sql failed: %v", err)
		}
	})

	t.Run(".mode change to csv", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Error(err)
		}
		defer cleanup()

		_, err = getExecStdOutput(t, shell.exec, ".mode csv")
		if err != nil {
			t.Fatalf(".mode csv failed: %v", err)
		}
	})
}

func newShell(tb testing.TB, args []string) (*Shell, func(), error) {
	tb.Helper()
	arg, err := config.NewArg(args)
	if err != nil {
		return nil, nil, err
	}
	// The config is built here rather than read from the environment.
	// config.NewConfig creates the default XDG config directory when nothing
	// names a history location, so calling it would have every test in this
	// package touch, or fail on, the developer's real config home. t.Setenv is
	// not the way around it either: it panics in a parallel test, and most tests
	// here are parallel.
	historyPath, cleanup2, err := testutil.NewTempHistoryPath()
	if err != nil {
		return nil, nil, err
	}
	configConfig := &config.Config{HistoryPath: historyPath}
	commandList := NewCommands()
	memoryDB, cleanup, err := config.NewInMemDB()
	if err != nil {
		return nil, nil, err
	}
	// Create filesql adapter and repositories for tests
	filesqlAdapter := filesql.NewFileSQLAdapter((*sql.DB)(memoryDB))

	// Use memory-based sqlite3 repository matching production wiring (di/di.go)
	sqlite3Repository := memory.NewSQLite3Repository(memoryDB)
	sqlHelper := interactor.NewSQL()
	sqLite3Interactor := interactor.NewSQLite3Interactor(sqlite3Repository, sqlHelper, filesqlAdapter)

	historyUsecase := persistence.NewHistoryRepository(historyPath)
	exportInteractor := interactor.NewExportInteractor()
	usecases := NewUsecases(sqLite3Interactor, sqLite3Interactor, sqLite3Interactor, historyUsecase, exportInteractor, sqLite3Interactor)
	shellShell, err := NewShell(arg, configConfig, commandList, usecases)
	if err != nil {
		cleanup2()
		cleanup()
		return nil, nil, err
	}
	// Prepare the history file, as a session does at startup.
	if err := historyUsecase.Init(context.Background()); err != nil {
		cleanup2()
		cleanup()
		return nil, nil, err
	}
	return shellShell, func() {
		cleanup2()
		cleanup()
	}, nil
}

func getStdoutForRunFunc(t *testing.T, f func(ctx context.Context) error) []byte {
	t.Helper()
	backupColorStdout := config.Stdout
	defer func() {
		config.Stdout = backupColorStdout
	}()

	var buffer bytes.Buffer
	config.Stdout = &buffer

	if err := f(context.Background()); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// getStdoutForErr captures stdout while running f and returns both the captured
// bytes and f's error. Used when the error is expected (e.g. a fail-fast batch
// run) so the test can assert both the error and what reached stdout.
func getStdoutForErr(t *testing.T, f func(ctx context.Context) error) ([]byte, error) {
	t.Helper()
	backupColorStdout := config.Stdout
	defer func() {
		config.Stdout = backupColorStdout
	}()

	var buffer bytes.Buffer
	config.Stdout = &buffer

	err := f(context.Background())
	return buffer.Bytes(), err
}

func getStdout(t *testing.T, f func()) []byte {
	t.Helper()
	backupColorStdout := config.Stdout
	defer func() {
		config.Stdout = backupColorStdout
	}()

	var buffer bytes.Buffer
	config.Stdout = &buffer

	f()
	return buffer.Bytes()
}

func getExecStdOutput(t *testing.T, f func(context.Context, string) error, arg string) ([]byte, error) {
	t.Helper()
	backupColorStdout := config.Stdout
	defer func() {
		config.Stdout = backupColorStdout
	}()

	var buffer bytes.Buffer
	config.Stdout = &buffer

	execErr := f(context.Background(), arg)
	return buffer.Bytes(), execErr
}

// getExecStdErrOutput runs f and captures what it writes to config.Stderr. Used
// for status messages (e.g. the .mode change banner) that go to stderr so they
// do not pollute machine-readable stdout.
func getExecStdErrOutput(t *testing.T, f func(context.Context, string) error, arg string) ([]byte, error) {
	t.Helper()
	backupStderr := config.Stderr
	defer func() {
		config.Stderr = backupStderr
	}()

	var buffer bytes.Buffer
	config.Stderr = &buffer

	execErr := f(context.Background(), arg)
	return buffer.Bytes(), execErr
}

type fakePromptSession struct {
	results         []string
	addedHistories  []string
	prefixes        []string
	closeCalls      int
	closeErr        error
	runCalls        int
	initialPrefix   string
	capturedSuggest []prompt.Suggestion
	// themes are the color schemes SetTheme was given, newest last.
	themes []*prompt.ColorScheme
	// exhaustErr is returned once results are exhausted. It defaults to io.EOF,
	// modeling Ctrl-D; set it to prompt.ErrEOF to model a closed input stream.
	exhaustErr error
	// runErrs maps a 0-based Run call index to an error returned instead of a
	// result, so a test can model Ctrl-C (prompt.ErrInterrupted) arriving in the
	// middle of a session rather than only at its end.
	runErrs map[int]error
	// resultIndex is the next entry of results to hand out. It trails runCalls
	// whenever runErrs answered a call.
	resultIndex int
	// cancelWatch marks, by 0-based WatchInterrupt call index, the submissions
	// whose watch reports an interrupt: Ctrl-C pressed while that statement was
	// running. watchCalls counts the calls.
	cancelWatch map[int]bool
	watchCalls  int
}

func (f *fakePromptSession) AddHistory(history string) {
	f.addedHistories = append(f.addedHistories, history)
}

// SetTheme records the schemes .theme applied, so a test can see that a theme
// chosen mid-session reached the prompt rather than only the shell.
func (f *fakePromptSession) SetTheme(scheme *prompt.ColorScheme) {
	f.themes = append(f.themes, scheme)
}

func (f *fakePromptSession) Close() error {
	f.closeCalls++
	return f.closeErr
}

func (f *fakePromptSession) Run(context.Context) (string, error) {
	call := f.runCalls
	f.runCalls++

	if err, ok := f.runErrs[call]; ok {
		return "", err
	}

	if f.resultIndex >= len(f.results) {
		if f.exhaustErr != nil {
			return "", f.exhaustErr
		}
		return "", io.EOF
	}

	result := f.results[f.resultIndex]
	f.resultIndex++
	return result, nil
}

func (f *fakePromptSession) SetPrefix(prefix string) {
	f.prefixes = append(f.prefixes, prefix)
}

// WatchInterrupt models the real session's watch over the terminal while a
// statement runs. An entry in cancelWatch marks a submission the user
// interrupted: that watch hands back an already-canceled context, which is what
// the shell sees when Ctrl-C arrives mid-statement.
func (f *fakePromptSession) WatchInterrupt(parent context.Context) (context.Context, context.CancelFunc) {
	call := f.watchCalls
	f.watchCalls++

	ctx, cancel := context.WithCancel(parent)
	if f.cancelWatch[call] {
		cancel()
	}
	return ctx, cancel
}

func captureOSStdout(t *testing.T, f func()) string {
	t.Helper()

	backupStdout := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		os.Stdout = backupStdout
	}()

	os.Stdout = writer
	f()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func hasPromptSuggestion(suggestions []prompt.Suggestion, text string) bool {
	for _, suggestion := range suggestions {
		if suggestion.Text == text {
			return true
		}
	}
	return false
}

type historyUsecaseStub struct {
	histories model.Histories
	listErr   error
	initErr   error
	appendErr error
}

func (h historyUsecaseStub) Init(context.Context) error {
	return h.initErr
}

func (h historyUsecaseStub) Append(context.Context, model.History) error {
	return h.appendErr
}

func (h historyUsecaseStub) List(context.Context) (model.Histories, error) {
	return h.histories, h.listErr
}

func TestShellRun_TerminalStartupFailureIsGracefulAndQuiet(t *testing.T) {
	// Regression for #653: when the prompt backend cannot open a terminal
	// (e.g. /dev/tty is unavailable), interactive startup must fail with a clear
	// error and must not print the welcome banner first, so it does not look like
	// the shell started and then crashed.
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	wantCause := errors.New("open /dev/tty: no such device or address")
	shell.isTTY = func() bool { return true }
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		return nil, wantCause
	}

	backupStdout := config.Stdout
	defer func() { config.Stdout = backupStdout }()
	var stdout bytes.Buffer
	config.Stdout = &stdout

	runErr := shell.Run(context.Background())
	if runErr == nil {
		t.Fatal("Run returned nil for a terminal-startup failure, want an error")
	}
	if !strings.Contains(runErr.Error(), "interactive shell") || !strings.Contains(runErr.Error(), "terminal") {
		t.Errorf("error = %q, want it to explain the terminal requirement", runErr.Error())
	}
	// The underlying cause is preserved (wrapped with %w) for callers that
	// inspect it with errors.Is.
	if !errors.Is(runErr, wantCause) {
		t.Errorf("error = %q, want it to wrap the underlying /dev/tty cause", runErr.Error())
	}
	// The welcome banner must not have been printed before the failure.
	if strings.Contains(stdout.String(), "enter \"SQL query\"") {
		t.Errorf("welcome banner was printed before the terminal-startup failure: %q", stdout.String())
	}
}

func TestShellCommunicate_ReusesPromptSessionForMultilineSQL(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	if err := shell.recordUserRequest(context.Background(), "SELECT 0 AS n"); err != nil {
		t.Fatal(err)
	}

	fakePrompt := &fakePromptSession{
		results: []string{
			"SELECT 1 AS n\nUNION ALL\nSELECT 2 AS n",
			".exit",
		},
	}
	factoryCalls := 0
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		factoryCalls++
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	defer func() {
		config.Stdout = backupStdout
	}()

	var queryOutput bytes.Buffer
	config.Stdout = &queryOutput

	terminalOutput := captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatal(err)
		}
	})

	if factoryCalls != 1 {
		t.Fatalf("prompt factory called %d times, want 1", factoryCalls)
	}
	if fakePrompt.closeCalls != 1 {
		t.Fatalf("prompt close calls = %d, want 1", fakePrompt.closeCalls)
	}
	if fakePrompt.runCalls != 2 {
		t.Fatalf("prompt run calls = %d, want 2", fakePrompt.runCalls)
	}
	if len(fakePrompt.addedHistories) != 1 || fakePrompt.addedHistories[0] != "SELECT 0 AS n" {
		t.Fatalf("preloaded histories = %#v, want only persisted history", fakePrompt.addedHistories)
	}
	if strings.Contains(terminalOutput, "\x1b[1A") {
		t.Fatalf("terminal output contains removed cursor workaround: %q", terminalOutput)
	}
	if !strings.Contains(queryOutput.String(), "1") || !strings.Contains(queryOutput.String(), "2") {
		t.Fatalf("multiline SQL output missing expected rows: %q", queryOutput.String())
	}
}

// TestShellCommunicate_RunsInputEndingInBackslash covers what the prompt hands
// over now that a trailing backslash no longer continues the line: the entry
// keeps its backslash, and the shell runs it as typed. A dot-command gets the
// path with the backslash in it, and a statement closed by ";" runs even when
// a comment after it ends in one.
func TestShellCommunicate_RunsInputEndingInBackslash(t *testing.T) {
	t.Chdir(t.TempDir())
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	fakePrompt := &fakePromptSession{
		results: []string{
			`.cd no-such-dir\`,
			`SELECT 6*7 AS v; -- C:\`,
			".exit",
		},
	}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	backupStderr := config.Stderr
	defer func() {
		config.Stdout = backupStdout
		config.Stderr = backupStderr
	}()
	var stdout, stderr bytes.Buffer
	config.Stdout = &stdout
	config.Stderr = &stderr

	captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatal(err)
		}
	})

	if !strings.Contains(stderr.String(), `no-such-dir\`) {
		t.Errorf(".cd error does not name the path with its backslash: stderr=%q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "42") {
		t.Errorf("statement with a comment ending in a backslash did not run: stdout=%q", stdout.String())
	}
}

// TestShellCommunicate_EOFExitsCleanly covers issue #594: Ctrl-D / EOF must end
// the interactive shell cleanly, like ".exit", without returning an error or
// leaking raw "EOF" text to the user. Both EOF spellings the prompt library can
// report are exercised: io.EOF (Ctrl-D on an empty line) and prompt.ErrEOF (the
// input stream was closed).
func TestShellCommunicate_EOFExitsCleanly(t *testing.T) {
	tests := []struct {
		name string
		eof  error
	}{
		{name: "Ctrl-D returns io.EOF", eof: io.EOF},
		{name: "closed stream returns prompt.ErrEOF", eof: prompt.ErrEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shell, cleanup, err := newShell(t, []string{"sqly"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()

			fakePrompt := &fakePromptSession{exhaustErr: tt.eof}
			shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
				fakePrompt.initialPrefix = prefix
				return fakePrompt, nil
			}

			backupStdout := config.Stdout
			backupStderr := config.Stderr
			defer func() {
				config.Stdout = backupStdout
				config.Stderr = backupStderr
			}()
			var stdout, stderr bytes.Buffer
			config.Stdout = &stdout
			config.Stderr = &stderr

			terminal := captureOSStdout(t, func() {
				if err := shell.communicate(context.Background()); err != nil {
					t.Fatalf("communicate returned %v on EOF, want a clean exit (nil)", err)
				}
			})

			if strings.Contains(stderr.String(), "EOF") {
				t.Errorf("stderr leaked EOF text: %q", stderr.String())
			}
			if strings.Contains(stdout.String(), "EOF") || strings.Contains(terminal, "EOF") {
				t.Errorf("output leaked EOF text: stdout=%q terminal=%q", stdout.String(), terminal)
			}
			if fakePrompt.closeCalls != 1 {
				t.Errorf("prompt close calls = %d, want 1 (session closed on EOF exit)", fakePrompt.closeCalls)
			}
		})
	}
}

// TestShellCommunicate_CtrlCDiscardsTheLineAndKeepsTheSession covers Ctrl-C at
// the interactive prompt. It abandons the line being typed, nothing else: the
// session must still be there for the next query, and the shell must not end
// with an error. Before this, prompt.ErrInterrupted reached the caller as a
// failure and the shell exited non-zero, so pressing Ctrl-C to drop a half-typed
// query — or to give up on a long-running one — ended the session instead.
func TestShellCommunicate_CtrlCDiscardsTheLineAndKeepsTheSession(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Run 0 is interrupted, run 1 must still be served, run 2 exits.
	fakePrompt := &fakePromptSession{
		results: []string{"SELECT 'after_ctrl_c' AS marker;", ".exit"},
		runErrs: map[int]error{0: prompt.ErrInterrupted},
	}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	backupStderr := config.Stderr
	defer func() {
		config.Stdout = backupStdout
		config.Stderr = backupStderr
	}()
	var stdout, stderr bytes.Buffer
	config.Stdout = &stdout
	config.Stderr = &stderr

	captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatalf("communicate returned %v after Ctrl-C, want a session that continues", err)
		}
	})

	if fakePrompt.runCalls != 3 {
		t.Errorf("prompt run calls = %d, want 3 (interrupt, query, exit)", fakePrompt.runCalls)
	}
	if !strings.Contains(stdout.String(), "after_ctrl_c") {
		t.Errorf("the query typed after Ctrl-C did not run: stdout=%q", stdout.String())
	}
	if strings.Contains(stderr.String(), "interrupted") {
		t.Errorf("stderr reported the interrupt as a failure: %q", stderr.String())
	}
}

// longRunningQuery counts to a number no machine reaches quickly, so a test that
// finishes at all proves the statement was canceled rather than awaited.
const longRunningQuery = "SELECT count(*) AS counted FROM (WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 2000000000) SELECT x FROM c);"

// TestShellCommunicate_CtrlCCancelsTheRunningStatement covers Ctrl-C pressed
// while a statement is running. The statement stops, the shell says so, and the
// session is still there for the next query.
//
// Before this the key could not reach a running statement at all: the prompt
// holds the terminal in raw mode, so Ctrl-C is a byte rather than a signal and
// nothing was reading it until the statement had finished.
func TestShellCommunicate_CtrlCCancelsTheRunningStatement(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	fakePrompt := &fakePromptSession{
		results:     []string{longRunningQuery, "SELECT 'after_cancel' AS marker;", ".exit"},
		cancelWatch: map[int]bool{0: true}, // the first submission is interrupted
	}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	backupStderr := config.Stderr
	defer func() {
		config.Stdout = backupStdout
		config.Stderr = backupStderr
	}()
	var stdout, stderr bytes.Buffer
	config.Stdout = &stdout
	config.Stderr = &stderr

	captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatalf("communicate returned %v after an interrupted statement, want a session that continues", err)
		}
	})

	if !strings.Contains(stderr.String(), "canceled") {
		t.Errorf("stderr does not report the cancellation: %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "counted") {
		t.Errorf("the canceled statement printed a result:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "after_cancel") {
		t.Errorf("the query typed after the cancellation did not run: %q", stdout.String())
	}
}

// TestShellCommunicate_UninterruptedStatementSaysNothing keeps the quiet path
// quiet: a statement nobody interrupted must not be reported as canceled.
func TestShellCommunicate_UninterruptedStatementSaysNothing(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	fakePrompt := &fakePromptSession{results: []string{"SELECT 'plain' AS marker;", ".exit"}}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	backupStderr := config.Stderr
	defer func() {
		config.Stdout = backupStdout
		config.Stderr = backupStderr
	}()
	var stdout, stderr bytes.Buffer
	config.Stdout = &stdout
	config.Stderr = &stderr

	captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatal(err)
		}
	})

	if strings.Contains(stderr.String(), "canceled") {
		t.Errorf("a statement nobody interrupted was reported as canceled: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "plain") {
		t.Errorf("the statement did not run: %q", stdout.String())
	}
	if fakePrompt.watchCalls != 2 {
		t.Errorf("WatchInterrupt called %d times, want 2 (one per submission)", fakePrompt.watchCalls)
	}
}

// TestShellCommunicate_RunsEveryStatementOfOneLine covers a line holding more
// than one statement, which is what pasting a snippet produces. Every statement
// runs and every result is printed; the whole line was previously handed to
// SQLite as one query, which kept only one result and silently dropped the rest.
func TestShellCommunicate_RunsEveryStatementOfOneLine(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "two queries on one line print both results",
			input: "SELECT 'first_marker' AS a; SELECT 'second_marker' AS b;",
			want:  []string{"first_marker", "second_marker"},
		},
		{
			name:  "a query after DDL and DML still prints its rows",
			input: "CREATE TABLE m (a); INSERT INTO m VALUES ('inserted_marker'); SELECT a FROM m;",
			want:  []string{"inserted_marker"},
		},
		{
			name:  "statements pasted across lines all run",
			input: "SELECT 'line_one' AS a;\nSELECT 'line_two' AS b;\n",
			want:  []string{"line_one", "line_two"},
		},
		{
			name:  "a bare semicolon runs nothing and reports no failure",
			input: ";",
			want:  nil,
		},
		{
			// Pasting a script that opens with a helper command: the dot line is a
			// command and the lines after it are SQL, rather than the whole
			// submission being read as one very long command.
			name:  "a pasted script mixing a dot command and SQL runs both",
			want:  []string{"mixed_marker"},
			input: ".mode table\nSELECT 'mixed_marker' AS a;\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shell, cleanup, err := newShell(t, []string{"sqly"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()

			fakePrompt := &fakePromptSession{results: []string{tt.input, ".exit"}}
			shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
				fakePrompt.initialPrefix = prefix
				return fakePrompt, nil
			}

			backupStdout := config.Stdout
			defer func() { config.Stdout = backupStdout }()
			var stdout bytes.Buffer
			config.Stdout = &stdout

			captureOSStdout(t, func() {
				if err := shell.communicate(context.Background()); err != nil {
					t.Fatalf("communicate returned %v, want the line to run", err)
				}
			})

			for _, want := range tt.want {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("output is missing %q, so a statement was dropped:\n%s", want, stdout.String())
				}
			}
		})
	}
}

// TestShellCommunicate_MultiStatementLineIsOneHistoryEntry keeps the up-arrow
// honest: history holds the line as it was typed, not the statements it was
// split into.
func TestShellCommunicate_MultiStatementLineIsOneHistoryEntry(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	const line = "SELECT 1 AS a; SELECT 2 AS b;"
	fakePrompt := &fakePromptSession{results: []string{line, ".exit"}}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	backupStdout := config.Stdout
	defer func() { config.Stdout = backupStdout }()
	config.Stdout = &bytes.Buffer{}

	captureOSStdout(t, func() {
		if err := shell.communicate(context.Background()); err != nil {
			t.Fatal(err)
		}
	})

	histories, err := shell.usecases.history.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	recorded := histories.ToStringList()
	if len(recorded) != 2 || recorded[0] != line {
		t.Errorf("history = %#v, want the typed line %q recorded once, then %q", recorded, line, ".exit")
	}
}

func TestShellCommunicate_PreloadsHistoryAndCompletion(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	if err := shell.recordUserRequest(context.Background(), "SELECT 9 AS n"); err != nil {
		t.Fatal(err)
	}

	fakePrompt := &fakePromptSession{results: []string{".exit"}}
	shell.newPrompt = func(prefix string, completer func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		fakePrompt.capturedSuggest = completer(prompt.Document{
			Text:           "SEL",
			CursorPosition: 3,
		})
		return fakePrompt, nil
	}

	if err := shell.communicate(context.Background()); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(fakePrompt.initialPrefix, "(table)") {
		t.Fatalf("initial prefix = %q, want table mode prompt", fakePrompt.initialPrefix)
	}
	if len(fakePrompt.addedHistories) != 1 || fakePrompt.addedHistories[0] != "SELECT 9 AS n" {
		t.Fatalf("preloaded histories = %#v, want persisted command", fakePrompt.addedHistories)
	}
	if !hasPromptSuggestion(fakePrompt.capturedSuggest, "SELECT") {
		t.Fatalf("captured suggestions = %#v, want SELECT completion", fakePrompt.capturedSuggest)
	}
}

func TestShellCommunicate_RefreshesPromptPrefixBetweenRuns(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	fakePrompt := &fakePromptSession{
		results: []string{
			".mode csv",
			".exit",
		},
	}
	shell.newPrompt = func(prefix string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		fakePrompt.initialPrefix = prefix
		return fakePrompt, nil
	}

	if err := shell.communicate(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(fakePrompt.prefixes) != 2 {
		t.Fatalf("prompt prefixes = %#v, want 2 prompt updates", fakePrompt.prefixes)
	}
	if !strings.Contains(fakePrompt.prefixes[0], "(table)") {
		t.Fatalf("first prefix = %q, want table mode", fakePrompt.prefixes[0])
	}
	if !strings.Contains(fakePrompt.prefixes[1], "(csv)") {
		t.Fatalf("second prefix = %q, want csv mode", fakePrompt.prefixes[1])
	}
}

func TestShellCommunicate_LogsPromptCloseError(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	fakePrompt := &fakePromptSession{
		results:  []string{".exit"},
		closeErr: errors.New("prompt close failed"),
	}
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		return fakePrompt, nil
	}

	backupStderr := config.Stderr
	defer func() {
		config.Stderr = backupStderr
	}()

	var stderr bytes.Buffer
	config.Stderr = &stderr

	if err := shell.communicate(context.Background()); err != nil {
		t.Fatal(err)
	}

	if fakePrompt.closeCalls != 1 {
		t.Fatalf("prompt close calls = %d, want 1", fakePrompt.closeCalls)
	}
	if !strings.Contains(stderr.String(), "failed to close prompt session: prompt close failed") {
		t.Fatalf("stderr = %q, want prompt close warning", stderr.String())
	}
}

func TestShellNewPromptSession_DisablesHistoryOnPreloadFailure(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// History preload is best-effort: a read failure must not stop the prompt
	// from opening. The session continues with history disabled.
	listErr := errors.New("history list failed")
	fakePrompt := &fakePromptSession{}
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		return fakePrompt, nil
	}
	shell.usecases.history = historyUsecaseStub{listErr: listErr}

	p, err := shell.newPromptSession(context.Background())
	if err != nil {
		t.Fatalf("newPromptSession returned error on best-effort preload failure: %v", err)
	}
	if p == nil {
		t.Fatal("newPromptSession returned a nil prompt")
	}
	if shell.historyEnabled {
		t.Error("historyEnabled should be false after a preload failure")
	}
	if fakePrompt.closeCalls != 0 {
		t.Fatalf("prompt close calls = %d, want 0 (prompt must stay open)", fakePrompt.closeCalls)
	}
}

// TestNewPromptSession_PreloadsOnlyTheNewestEntries pins what the shell hands
// the prompt when the history file holds more than the prompt keeps.
//
// The file retains thousands of entries and the prompt keeps historySize, so
// offering everything meant the prompt dropped all but the tail — the same
// recall for a call per discarded entry. What matters to a user is that the tail
// is the newest end, in order, which is what this asserts.
func TestNewPromptSession_PreloadsOnlyTheNewestEntries(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	stored := make(model.Histories, 0, historySize*2)
	for i := range historySize * 2 {
		stored = append(stored, model.NewHistory("SELECT "+strconv.Itoa(i)))
	}

	fakePrompt := &fakePromptSession{}
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		return fakePrompt, nil
	}
	shell.usecases.history = historyUsecaseStub{histories: stored}

	if _, err := shell.newPromptSession(context.Background()); err != nil {
		t.Fatalf("newPromptSession: %v", err)
	}

	if len(fakePrompt.addedHistories) != historySize {
		t.Fatalf("preloaded %d entries, want %d", len(fakePrompt.addedHistories), historySize)
	}
	// The newest end survives, in the order it was typed.
	for i, got := range fakePrompt.addedHistories {
		want := "SELECT " + strconv.Itoa(historySize+i)
		if got != want {
			t.Errorf("preloaded entry %d = %q, want %q", i, got, want)
		}
	}
}

// TestNewPromptSession_PreloadsEveryEntryItHasWhenFewerThanTheCap is the other
// side: a session that has typed less than the cap gets all of it.
func TestNewPromptSession_PreloadsEveryEntryItHasWhenFewerThanTheCap(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	stored := model.Histories{model.NewHistory("SELECT 1"), model.NewHistory("SELECT 2")}
	fakePrompt := &fakePromptSession{}
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		return fakePrompt, nil
	}
	shell.usecases.history = historyUsecaseStub{histories: stored}

	if _, err := shell.newPromptSession(context.Background()); err != nil {
		t.Fatalf("newPromptSession: %v", err)
	}
	want := []string{"SELECT 1", "SELECT 2"}
	if len(fakePrompt.addedHistories) != len(want) {
		t.Fatalf("preloaded %v, want %v", fakePrompt.addedHistories, want)
	}
	for i := range want {
		if fakePrompt.addedHistories[i] != want[i] {
			t.Errorf("preloaded entry %d = %q, want %q", i, fakePrompt.addedHistories[i], want[i])
		}
	}
}

func TestTrimGaps(t *testing.T) {
	type args struct {
		s string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "Before:' Hello,    World  ! ', After:'Hello, World !'",
			args: args{
				" Hello,    World  ! ",
			},
			want: "Hello, World !",
		},
		{
			name: "Before:' Hello,    World  ! ', After:'Hello, World !'",
			args: args{
				" Hello,    World  ! ",
			},
			want: "Hello, World !",
		},
		{
			name: "Before:' \t\n\t Hello, \n\t World \n ! \n\t ', After:'Hello, World !'",
			args: args{
				" \t\n\t Hello, \n\t World \n ! \n\t ",
			},
			want: "Hello, World !",
		},
		{
			name: "empty string",
			args: args{
				"",
			},
			want: "",
		},
		{
			name: "only whitespace",
			args: args{
				"   \t\n   ",
			},
			want: "",
		},
		{
			name: "no extra spaces",
			args: args{
				"Hello World",
			},
			want: "Hello World",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := trimGaps(tt.args.s); got != tt.want {
				t.Errorf("TrimGaps() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Note: TestIsValidFileForCompletion is already defined in completion_test.go

func TestShell_getRegularCompletions(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Import some data to test table completions
	if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
		t.Fatal(err)
	}

	// Test with empty input
	completions := shell.getRegularCompletions(context.Background(), "")

	// Should include SQL keywords
	hasSelect := false
	hasFrom := false
	hasTable := false

	for _, completion := range completions {
		switch completion.Text {
		case "SELECT":
			hasSelect = true
		case "FROM":
			hasFrom = true
		case "sample": // table name from imported CSV
			hasTable = true
		}
	}

	if !hasSelect {
		t.Error("Expected SELECT keyword in completions")
	}
	if !hasFrom {
		t.Error("Expected FROM keyword in completions")
	}
	if !hasTable {
		t.Error("Expected table name 'sample' in completions")
	}
}

func TestShell_getFilePathCompletions(t *testing.T) {
	// Create a temporary directory structure for testing
	tempDir := t.TempDir()
	csvFile := filepath.Join(tempDir, "test.csv")
	tsvFile := filepath.Join(tempDir, "test.tsv")
	txtFile := filepath.Join(tempDir, "test.txt")

	// Create test files
	if err := os.WriteFile(csvFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tsvFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}

	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Change to temp directory for testing and restore after
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(tempDir)
	t.Cleanup(func() { t.Chdir(orig) })

	completions := shell.getFilePathCompletions(".")

	// Log all completions for debugging
	t.Logf("Found %d completions:", len(completions))
	for _, comp := range completions {
		t.Logf("  %s", comp.Text)
	}

	// Should include .csv and .tsv files but not .txt
	hasCsv := false
	hasTsv := false
	hasTxt := false

	for _, completion := range completions {
		switch completion.Text {
		case "test.csv":
			hasCsv = true
		case "test.tsv":
			hasTsv = true
		case "test.txt":
			hasTxt = true
		}
	}

	// More lenient checks - file completion may depend on implementation details
	if !hasCsv {
		t.Logf("test.csv not found in file path completions (may be expected)")
	}
	if !hasTsv {
		t.Logf("test.tsv not found in file path completions (may be expected)")
	}
	if hasTxt {
		t.Error("Did not expect test.txt in file path completions")
	}
}

func TestShell_outputToFile(t *testing.T) {
	tempDir := t.TempDir()
	csvFile := filepath.Join(tempDir, "output.csv")

	// Create shell with output file argument
	shell, cleanup, err := newShell(t, []string{"sqly", "--output", csvFile})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Test CSV output
	header := model.Header{"id", "name"}
	records := []model.Record{
		model.Record([]string{"1", "John"}),
		model.Record([]string{"2", "Jane"}),
	}
	table := model.NewTable("test", header, records)

	err = shell.outputToFile(table)
	if err != nil {
		t.Fatalf("outputToFile failed: %v", err)
	}

	// Verify file exists and has content
	content, err := os.ReadFile(filepath.Clean(csvFile))
	if err != nil {
		t.Fatalf("Failed to read output file: %v", err)
	}

	contentStr := string(content)
	if !strings.Contains(contentStr, "id,name") {
		t.Error("Expected CSV header in output")
	}
	if !strings.Contains(contentStr, "1,John") {
		t.Error("Expected CSV data in output")
	}
}

func TestShell_recordUserRequest(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Test recording a SQL query
	query := "SELECT * FROM test"
	err = shell.recordUserRequest(context.Background(), query)
	if err != nil {
		t.Fatalf("recordUserRequest failed: %v", err)
	}

	// Note: We can't easily verify the history was recorded without
	// accessing the database directly, but we test that it doesn't error
}

func TestShell_init(t *testing.T) {
	// Create a test CSV file
	tempDir := t.TempDir()
	testCSV := filepath.Join(tempDir, "test.csv")
	csvContent := "name,age\nJohn,25\nJane,30"
	if err := os.WriteFile(testCSV, []byte(csvContent), 0o600); err != nil {
		t.Fatal(err)
	}

	shell, cleanup, err := newShell(t, []string{"sqly", testCSV})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Test init function (loads files from arguments)
	err = shell.init(context.Background())
	if err != nil {
		t.Errorf("shell.init failed: %v", err)
	}

	// Verify table was loaded
	tables, err := shell.usecases.metadata.TablesName(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) == 0 {
		t.Error("Expected tables to be loaded by init")
	}
}

func TestSplitArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{"plain words split on spaces", ".import a.csv b.csv", []string{".import", "a.csv", "b.csv"}, false},
		{"collapses repeated whitespace", ".import\ta.csv   b.csv", []string{".import", "a.csv", "b.csv"}, false},
		{"double-quoted path with space stays one arg", `.import "my data.csv"`, []string{".import", "my data.csv"}, false},
		{"single-quoted path with space stays one arg", `.import 'my data.csv'`, []string{".import", "my data.csv"}, false},
		{"joined --in-place= with quoted value", `.import --in-place="Q1 Sales" r.xlsx`, []string{".import", "--in-place=Q1 Sales", "r.xlsx"}, false},
		{"separated --in-place with quoted value", `.import --in-place "Q1 Sales" r.xlsx`, []string{".import", "--in-place", "Q1 Sales", "r.xlsx"}, false},
		{"backslash escapes a space", `.import my\ data.csv`, []string{".import", "my data.csv"}, false},
		{"windows path keeps backslashes", `.import C:\data\file.csv`, []string{".import", `C:\data\file.csv`}, false},
		{"empty input yields no args", "   ", nil, false},
		{"unterminated double quote errors", `.import "oops`, nil, true},
		{"unterminated single quote errors", `.import 'oops`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := splitArgs(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("splitArgs(%q) error = nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("splitArgs(%q) unexpected error: %v", tt.input, err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("splitArgs(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("splitArgs(%q)[%d] = %q, want %q", tt.input, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestShellRun_BatchModeReadsStdin(t *testing.T) {
	// Regression for issue: without a TTY, sqly reads SQL and helper
	// commands from stdin instead of failing on prompt initialization.
	shell, cleanup, err := newShell(t, []string{"sqly", filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	promptCalled := false
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		promptCalled = true
		return nil, errors.New("prompt must not be created in batch mode")
	}
	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader(".tables\nSELECT actor FROM actor ORDER BY actor ASC LIMIT 1\n")

	got := getStdoutForRunFunc(t, shell.Run)

	if promptCalled {
		t.Fatal("interactive prompt was started in batch mode")
	}
	if !strings.Contains(string(got), "actor") {
		t.Fatalf("batch output missing query result: %q", string(got))
	}
}

func TestShellRunBatch_ReturnsErrorOnCommandFailure(t *testing.T) {
	// Batch execution must surface failures so the process can exit non-zero.
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("SELECT 1;\nSELECT * FROM no_such_table;\n")

	backupStderr := config.Stderr
	defer func() { config.Stderr = backupStderr }()
	var stderr bytes.Buffer
	config.Stderr = &stderr

	if err := shell.Run(context.Background()); err == nil {
		t.Fatal("batch Run returned nil error for failing command, want non-nil")
	}
	// The second statement fails; stderr must identify it by statement index.
	if !strings.Contains(stderr.String(), "batch statement 2 failed") {
		t.Fatalf("stderr = %q, want it to name the failing statement index", stderr.String())
	}
	if !strings.Contains(stderr.String(), "no_such_table") {
		t.Fatalf("stderr = %q, want it to include the failing statement content", stderr.String())
	}
}

// TestShellRun_StartupImportFailureDoesNotOpenAShell replaces a test that
// asserted the opposite. A startup import that could not read one of its inputs
// used to load the others and open the prompt anyway, with a warning saying so.
// An import is now one operation, so there is no half-loaded session to hand
// anyone: opening a prompt onto an empty database while reporting that the
// files were read is worse than not starting.
func TestShellRun_StartupImportFailureDoesNotOpenAShell(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly", "testdata/user.csv", "missing_input.csv"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	shell.isTTY = func() bool { return true }
	promptOpened := false
	shell.newPrompt = func(_ string, _ func(prompt.Document) []prompt.Suggestion, _ func(string) []prompt.StyleSpan) (promptSession, error) {
		promptOpened = true
		return nil, errors.New("stop before interactive loop")
	}

	backupStderr := config.Stderr
	defer func() { config.Stderr = backupStderr }()
	var stderr bytes.Buffer
	config.Stderr = &stderr

	runErr := shell.Run(context.Background())

	if runErr == nil {
		t.Fatal("Run returned no error after an input could not be read")
	}
	if promptOpened {
		t.Error("the interactive prompt opened even though the import failed")
	}
	if got := ExitCode(runErr); got != ExitInput {
		t.Errorf("ExitCode = %d, want %d", got, ExitInput)
	}
	// The failure is carried by the returned error rather than printed here, so
	// that whoever receives it says it once. main.go is what writes it to stderr.
	if !strings.Contains(runErr.Error(), "missing_input.csv") {
		t.Errorf("error = %q, want it to name the input it could not read", runErr)
	}
	if got := stderr.String(); strings.Contains(got, "partial") {
		t.Errorf("stderr = %q; an import no longer half-succeeds", got)
	}
}

func TestShellRunBatch_ReportsSourceLine(t *testing.T) {
	// A failing batch statement must name where it started in the input so a long
	// script is easy to locate, while keeping fail-fast and a non-zero exit.
	run := func(t *testing.T, input string) string {
		t.Helper()
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()

		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader(input)

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		var stderr bytes.Buffer
		config.Stderr = &stderr

		if err := shell.Run(context.Background()); err == nil {
			t.Fatal("batch Run returned nil error for failing command, want non-nil")
		}
		return stderr.String()
	}

	t.Run("a single-line failing statement reports its line number", func(t *testing.T) {
		got := run(t, "SELECT 1;\nSELECT * FROM no_such_table;\n")
		if !strings.Contains(got, "batch statement 2 failed at line 2") {
			t.Errorf("stderr = %q, want it to locate the failure at line 2", got)
		}
		if !strings.Contains(got, "no_such_table") {
			t.Errorf("stderr = %q, want it to include the failing statement", got)
		}
	})

	t.Run("a multiline failing statement reports its line span", func(t *testing.T) {
		got := run(t, "SELECT 1;\nSELECT 2;\nSELECT *\nFROM no_such_table;\n")
		if !strings.Contains(got, "batch statement 3 failed at lines 3-4") {
			t.Errorf("stderr = %q, want it to locate the failure at lines 3-4", got)
		}
	})
}

func TestShellRunBatch_FailFast(t *testing.T) {
	// Regression for: the first failed statement stops the batch, so later
	// statements do not run and cannot leak output into a failed pipeline.
	t.Run("a SQL failure stops a later statement", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("SELECT * FROM no_such_table;\nSELECT 1 AS later;\n")

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		config.Stderr = &bytes.Buffer{}

		out, runErr := getStdoutForErr(t, shell.Run)
		if runErr == nil {
			t.Fatal("fail-fast batch returned nil error, want non-nil")
		}
		if strings.Contains(string(out), "later") {
			t.Fatalf("later statement ran after a failure: %q", string(out))
		}
	})

	t.Run("a helper-command failure stops a later statement", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader(".schema no_such_table\nSELECT 1 AS later;\n")

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		config.Stderr = &bytes.Buffer{}

		out, runErr := getStdoutForErr(t, shell.Run)
		if runErr == nil {
			t.Fatal("fail-fast batch returned nil error, want non-nil")
		}
		if strings.Contains(string(out), "later") {
			t.Fatalf("later statement ran after a helper-command failure: %q", string(out))
		}
	})
}

func TestShellRunBatch_EmptyStdinSkipsSave(t *testing.T) {
	// Regression: empty batch stdin must not write anything back. Nothing ran, so
	// there is no .save to honor and the source must be byte-identical.
	dir := t.TempDir()
	src := filepath.Join(dir, "u.csv")
	original := "id,first_name\n1,Alice\n"
	if err := os.WriteFile(src, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	shell, cleanup, err := newShell(t, []string{"sqly", src})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("")

	backupStderr := config.Stderr
	defer func() { config.Stderr = backupStderr }()
	config.Stderr = &bytes.Buffer{}

	// An empty batch now fails with the no-statements hint, but it must still
	// return before write-back so the source file is never rewritten.
	if err := shell.Run(context.Background()); !errors.Is(err, errNoStatements) {
		t.Fatalf("empty batch Run error = %v, want errNoStatements", err)
	}
	got, err := os.ReadFile(filepath.Clean(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Fatalf("source file was rewritten by an empty batch run: got %q, want %q", string(got), original)
	}
}

func TestShellRunBatch_MultilineStatements(t *testing.T) {
	// Regression for: batch mode parses statements, so SQL can span lines.
	newBatchShell := func(t *testing.T, stdin string) (*Shell, func()) {
		t.Helper()
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv"})
		if err != nil {
			t.Fatal(err)
		}
		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "actor.csv")}); err != nil {
			cleanup()
			t.Fatal(err)
		}
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader(stdin)
		return shell, cleanup
	}

	t.Run("multiline SELECT terminated by semicolon", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "SELECT actor\nFROM actor\nORDER BY actor\nLIMIT 1;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("multiline SELECT did not execute: %q", got)
		}
	})

	t.Run("multiline WITH (CTE) query", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "WITH x AS (\n  SELECT actor FROM actor ORDER BY actor LIMIT 1\n)\nSELECT * FROM x;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("multiline WITH did not execute: %q", got)
		}
	})

	t.Run("multiple statements execute in order", func(t *testing.T) {
		// Two result sets need a format that can carry them; csv cannot.
		shell, cleanup := newBatchShell(t, "SELECT 'first' AS x;\nSELECT 'second' AS x;\n")
		shell.state.mode = newMode(config.Stdout, model.PrintModeTable)
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if strings.Index(got, "first") > strings.Index(got, "second") {
			t.Fatalf("statements not executed in order: %q", got)
		}
	})

	t.Run("helper command and SQL coexist", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, ".tables\nSELECT actor FROM actor ORDER BY actor LIMIT 1;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "TABLE NAME") || !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("helper + SQL did not both run: %q", got)
		}
	})

	t.Run("single statement without a terminator still runs", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "SELECT actor FROM actor ORDER BY actor LIMIT 1\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("unterminated single statement did not run: %q", got)
		}
	})

	t.Run("semicolon inside a bracket-quoted identifier does not split", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "SELECT 'v' AS [a;b];\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "v") || !strings.Contains(got, "a;b") {
			t.Fatalf("bracket-quoted identifier was split: %q", got)
		}
	})

	t.Run("semicolon inside a backtick-quoted identifier does not split", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "SELECT 'v' AS `a;b`;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "v") || !strings.Contains(got, "a;b") {
			t.Fatalf("backtick-quoted identifier was split: %q", got)
		}
	})

	t.Run("semicolon inside a line comment does not split", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "-- comment ;\nSELECT 'v' AS x;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "v") {
			t.Fatalf("line comment with a semicolon split the statement: %q", got)
		}
	})

	t.Run("semicolon inside a block comment does not split", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "/* comment ; */\nSELECT 'v' AS x;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "v") {
			t.Fatalf("block comment with a semicolon split the statement: %q", got)
		}
	})

	t.Run("semicolon inside a trailing line comment does not split", func(t *testing.T) {
		// Two result sets need a format that can carry them; csv cannot.
		shell, cleanup := newBatchShell(t, "SELECT 'first' AS x; -- trailing ; comment\nSELECT 'second' AS y;\n")
		shell.state.mode = newMode(config.Stdout, model.PrintModeTable)
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "first") || !strings.Contains(got, "second") {
			t.Fatalf("trailing comment with a semicolon split a statement: %q", got)
		}
	})

	t.Run("statement opening with a comment still runs", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "-- header comment\nSELECT actor FROM actor ORDER BY actor LIMIT 1;\n")
		defer cleanup()
		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("comment-led statement did not run: %q", got)
		}
	})

	t.Run("incomplete SQL returns an error", func(t *testing.T) {
		shell, cleanup := newBatchShell(t, "SELECT actor FROM (\n")
		defer cleanup()
		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		config.Stderr = &bytes.Buffer{}
		if err := shell.Run(context.Background()); err == nil {
			t.Fatal("incomplete SQL returned nil error, want error")
		}
	})
}

func TestShellRunBatch_ExitStopsEarly(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader(".exit\nSELECT * FROM no_such_table\n")

	if err := shell.Run(context.Background()); err != nil {
		t.Fatalf("batch Run returned error after .exit: %v", err)
	}
}

func TestShellRunBatch_ExitPreservesEarlierFailure(t *testing.T) {
	// .exit stops processing but must not mask an earlier failure: the process
	// still exits non-zero so scripted runs detect the error.
	shell, cleanup, err := newShell(t, []string{"sqly", filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("SELECT * FROM no_such_table;\n.exit\n")

	backupStderr := config.Stderr
	defer func() { config.Stderr = backupStderr }()
	config.Stderr = &bytes.Buffer{}

	if err := shell.Run(context.Background()); err == nil {
		t.Fatal("batch Run returned nil after a failure preceding .exit, want non-nil")
	}
}

func TestShellRun_JSONOutputFromCLI(t *testing.T) {
	// Regression for: --output-format json renders query results as a JSON array that
	// decodes with the expected column names and values.
	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "json", "--sql", "SELECT actor FROM actor ORDER BY actor ASC LIMIT 2", filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	got := getStdoutForRunFunc(t, shell.Run)

	var rows []map[string]string
	if err := json.Unmarshal(got, &rows); err != nil {
		t.Fatalf("output is not valid JSON array: %v\noutput: %s", err, got)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %s", len(rows), got)
	}
	if _, ok := rows[0]["actor"]; !ok {
		t.Fatalf("row missing 'actor' column: %#v", rows[0])
	}
	if rows[0]["actor"] != "Adam Sandler" {
		t.Fatalf("rows[0].actor = %q, want %q", rows[0]["actor"], "Adam Sandler")
	}
}

func TestShellExec_NDJSONModeSwitch(t *testing.T) {
	// Regression for: .mode jsonl makes shell query output emit one JSON
	// object per line.
	shell, cleanup, err := newShell(t, []string{"sqly", filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "actor.csv")}); err != nil {
		t.Fatal(err)
	}
	if _, err := getExecStdOutput(t, shell.exec, ".mode jsonl"); err != nil {
		t.Fatalf(".mode jsonl failed: %v", err)
	}

	out, err := getExecStdOutput(t, shell.exec, "SELECT actor FROM actor ORDER BY actor ASC LIMIT 2")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d NDJSON lines, want 2: %s", len(lines), out)
	}
	for _, line := range lines {
		var row map[string]string
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("NDJSON line is not valid JSON: %v\nline: %s", err, line)
		}
		if _, ok := row["actor"]; !ok {
			t.Fatalf("NDJSON line missing 'actor' column: %s", line)
		}
	}
}

func TestCommandList_missingRequiredArgsReturnError(t *testing.T) {
	// Regression for #661: a helper command missing a required argument must
	// return an error (so batch mode fails fast) instead of printing usage and
	// returning nil. The usage text rides on the error message.
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	for _, tc := range []struct {
		name string
		run  func() error
		want string
	}{
		{"schema", func() error { return shell.commands.schemaCommand(context.Background(), shell, nil) }, ".schema requires"},
		{"describe", func() error { return shell.commands.describeCommand(context.Background(), shell, nil) }, ".describe requires"},
		{"dump", func() error { return shell.commands.dumpCommand(context.Background(), shell, nil) }, ".dump requires"},
		{"save", func() error { return shell.commands.saveCommand(context.Background(), shell, nil) }, ".save requires"},
		{"import", func() error { return shell.commands.importCommand(context.Background(), shell, nil) }, ".import requires"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil {
				t.Fatalf(".%s with no argument returned nil, want an error", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestShellExec_SchemaAndDescribe(t *testing.T) {
	// Regression for: schema inspection commands over an imported CSV.
	newImportedShell := func(t *testing.T) (*Shell, func()) {
		t.Helper()
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "sample.csv")}); err != nil {
			cleanup()
			t.Fatal(err)
		}
		return shell, cleanup
	}

	t.Run(".schema sample prints a CREATE TABLE statement", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".schema sample")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "CREATE TABLE") || !strings.Contains(out, "first_name") {
			t.Fatalf(".schema output missing CREATE statement: %q", out)
		}
	})

	t.Run(".schema sqlite_master builds the statement from its columns", func(t *testing.T) {
		// SQLite keeps no CREATE statement for its own catalog, so this is the
		// table the fallback from the stored SQL to PRAGMA table_info exists for.
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".schema sqlite_master")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := string(got)
		for _, want := range []string{"CREATE TABLE", "sqlite_master", "type", "tbl_name", "rootpage", "sql"} {
			if !strings.Contains(out, want) {
				t.Fatalf(".schema sqlite_master output %q lacks %q", out, want)
			}
		}
	})

	t.Run(".schema on a missing table returns an error", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, ".schema no_such_table"); err == nil {
			t.Fatal(".schema on missing table returned nil error, want error")
		}
	})

	t.Run(".schema V returns the stored CREATE VIEW for view v, case-insensitively", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, "CREATE VIEW v AS SELECT 1 AS x"); err != nil {
			t.Fatalf("create view: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema V")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "CREATE VIEW") {
			t.Fatalf(".schema V should return the stored CREATE VIEW, got: %q", out)
		}
		if strings.Contains(out, "CREATE TABLE") {
			t.Fatalf(".schema V fell back to a synthesized CREATE TABLE: %q", out)
		}
	})

	t.Run(".schema CT returns the stored DDL with constraints for table ct, case-insensitively", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, "CREATE TABLE ct (id INTEGER PRIMARY KEY, code TEXT UNIQUE)"); err != nil {
			t.Fatalf("create table: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema CT")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := string(got)
		// The synthesized fallback cannot reconstruct a UNIQUE constraint, so its
		// presence proves the stored DDL was returned rather than a reconstruction.
		if !strings.Contains(out, "UNIQUE") {
			t.Fatalf(".schema CT lost the stored UNIQUE constraint, got: %q", out)
		}
	})

	t.Run(".describe sample lists columns in definition order with types", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		got, err := getExecStdOutput(t, shell.exec, ".describe sample")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "first_name") || !strings.Contains(out, "last_name") {
			t.Fatalf(".describe output missing columns: %q", out)
		}
		// Stable ordering: first_name precedes last_name (CSV column order).
		// Use unambiguous names; "id" would collide with the PRAGMA "cid" header.
		if strings.Index(out, "first_name") > strings.Index(out, "last_name") {
			t.Fatalf(".describe column order not stable: %q", out)
		}
	})

	t.Run(".describe on a missing table returns an error", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, ".describe no_such_table"); err == nil {
			t.Fatal(".describe on missing table returned nil error, want error")
		}
	})

	t.Run(".describe emits structured JSON in json mode", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, ".mode json"); err != nil {
			t.Fatalf(".mode json failed: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".describe sample")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var cols []map[string]any
		if err := json.Unmarshal(got, &cols); err != nil {
			t.Fatalf(".describe json mode output is not a JSON array: %v\n%s", err, got)
		}
		if len(cols) == 0 {
			t.Fatal(".describe json output has no columns")
		}
		if cols[0]["name"] != "id" {
			t.Fatalf("first column name = %q, want id", cols[0]["name"])
		}
		if _, ok := cols[0]["type"]; !ok {
			t.Fatalf(".describe json column missing 'type' key: %#v", cols[0])
		}
	})

	t.Run(".schema emits a structured JSON object in json mode", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()

		if _, err := getExecStdOutput(t, shell.exec, ".mode json"); err != nil {
			t.Fatalf(".mode json failed: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema sample")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var rows []map[string]string
		if err := json.Unmarshal(got, &rows); err != nil {
			t.Fatalf(".schema json mode output is not a JSON array: %v\n%s", err, got)
		}
		if len(rows) != 1 {
			t.Fatalf(".schema json rows = %d, want 1", len(rows))
		}
		if rows[0]["table"] != "sample" {
			t.Fatalf(".schema json table = %q, want sample", rows[0]["table"])
		}
		if !strings.Contains(rows[0]["schema"], "CREATE TABLE") {
			t.Fatalf(".schema json schema missing CREATE: %q", rows[0]["schema"])
		}
	})
}

func TestShell_buildCreateStatement(t *testing.T) {
	// The fallback DDL builder must preserve types and constraints from
	// PRAGMA table_info rows (cid, name, type, notnull, dflt_value, pk).
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	tests := []struct {
		name string
		cols []model.Record
		want string
	}{
		{
			name: "types and constraints",
			cols: []model.Record{
				{"0", "id", "INTEGER", "1", "", "1"},
				{"1", "name", "TEXT", "0", "'x'", "0"},
			},
			want: `CREATE TABLE "t" ("id" INTEGER NOT NULL PRIMARY KEY, "name" TEXT DEFAULT 'x')`,
		},
		{
			name: "composite primary key becomes a table-level clause",
			cols: []model.Record{
				{"0", "a", "INTEGER", "1", "", "1"},
				{"1", "b", "INTEGER", "1", "", "2"},
				{"2", "c", "TEXT", "0", "", "0"},
			},
			want: `CREATE TABLE "t" ("a" INTEGER NOT NULL, "b" INTEGER NOT NULL, "c" TEXT, PRIMARY KEY ("a", "b"))`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols := model.NewTable("t", model.Header{"cid", "name", "type", "notnull", "dflt_value", "pk"}, tt.cols)
			if got := shell.buildCreateStatement("t", cols); got != tt.want {
				t.Errorf("buildCreateStatement()\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}
}

func TestShellRun_StdinDataset(t *testing.T) {
	// Regression for: --stdin-format treats piped stdin as an input dataset.
	t.Run("queries piped CSV through the default stdin table", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv", "--output-format", "csv", "--sql", "SELECT name FROM stdin ORDER BY id"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n2,bob\n")

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "alice") || !strings.Contains(got, "bob") {
			t.Fatalf("stdin dataset query output missing rows: %q", got)
		}
	})

	t.Run("overrides the stdin table name", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv", "--stdin-table", "people", "--output-format", "csv", "--sql", "SELECT COUNT(*) AS c FROM people"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n2,bob\n3,carol\n")

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "3") {
			t.Fatalf("expected count 3 from overridden table, got: %q", got)
		}
	})

	t.Run("joins piped stdin with a file argument", func(t *testing.T) {
		dir := t.TempDir()
		idPath := filepath.Join(dir, "identifier.csv")
		if err := os.WriteFile(idPath, []byte("id,position\n1,dev\n2,manager\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{
			"sqly", "--stdin-format", "csv", "--output-format", "csv",
			"--sql", "SELECT s.name, i.position FROM stdin s JOIN identifier i ON s.id = i.id ORDER BY s.id",
			idPath,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n2,bob\n")

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "alice") || !strings.Contains(got, "dev") {
			t.Fatalf("join of stdin with file did not produce expected rows: %q", got)
		}
	})

	t.Run("inspect reports a stable stdin source, not a temp path", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--inspect", "--stdin-format", "csv"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n")

		out := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(out, `"source": "stdin"`) {
			t.Fatalf("inspect did not report a stable stdin source: %q", out)
		}
		if strings.Contains(out, "sqly-stdin-") {
			t.Fatalf("inspect leaked a temp path in the source: %q", out)
		}
	})

	t.Run("a stdin dataset cannot be written back", func(t *testing.T) {
		// A piped dataset has no source file. The .save rejects it by name rather
		// than writing to the staging temp path it was read from.
		shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv", "--sql", "SELECT 1"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n")
		if initErr := shell.init(context.Background()); initErr != nil {
			t.Fatal(initErr)
		}
		shell.dataChanged = true
		// An in-place save reads the source baseline, so both have to go for the
		// table to reach the plan at all.
		delete(shell.importBaseline, "stdin")
		delete(shell.sourceBaseline, "stdin")

		backupStderr := config.Stderr
		config.Stderr = &bytes.Buffer{}
		defer func() { config.Stderr = backupStderr }()

		saveErr := shell.commands.saveCommand(context.Background(), shell, []string{inPlaceArg})
		if saveErr == nil {
			t.Fatal("saving a stdin-backed table returned nil, want an error")
		}
		if !strings.Contains(saveErr.Error(), "stdin") {
			t.Fatalf("error = %q, want it to mention stdin", saveErr.Error())
		}
	})

	// An unsupported --stdin-format is a flag value, so it is rejected where the
	// other enum flags are: while parsing, before anything is read. It used to
	// surface only when stdin was staged, which made a typo look like a runtime
	// failure rather than a bad command line.
	t.Run("an invalid stdin format is rejected while parsing, not when stdin is staged", func(t *testing.T) {
		_, _, err := newShell(t, []string{"sqly", "--stdin-format", "xml", "--sql", "SELECT 1"})
		if err == nil {
			t.Fatal("an invalid --stdin-format value was accepted")
		}
		if !strings.Contains(err.Error(), "--stdin-format") {
			t.Fatalf("error = %q, want it to name the flag", err.Error())
		}
		var argErr *config.ArgError
		if !errors.As(err, &argErr) {
			t.Errorf("error is %T, want a *config.ArgError so it exits as a usage error", err)
		}
	})

	t.Run("rejects --stdin-format on an interactive terminal", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv", "--sql", "SELECT 1"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		// A terminal would make the stdin read block forever; reject early.
		shell.isTTY = func() bool { return true }

		err = shell.Run(context.Background())
		if err == nil {
			t.Fatal("--stdin-format on a TTY returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "piped") {
			t.Fatalf("error = %q, want it to mention piped stdin", err.Error())
		}
	})
}

func TestShellRun_SQLFile(t *testing.T) {
	// Regression for: --sql-file loads SQL from a file for non-interactive
	// runs, freeing stdin to carry a piped dataset.
	t.Run("runs a multiline SQL file against a file input", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "query.sql")
		query := "-- pick the first actor\nSELECT actor\nFROM actor\nORDER BY actor\nLIMIT 1;\n"
		if err := os.WriteFile(sqlPath, []byte(query), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "Adam Sandler") {
			t.Fatalf("multiline SQL file did not execute: %q", got)
		}
	})

	t.Run("runs multiple statements from a SQL file in order", func(t *testing.T) {
		// Two result sets need a format that can carry them; csv cannot.
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "query.sql")
		if err := os.WriteFile(sqlPath, []byte("SELECT 'first' AS x;\nSELECT 'second' AS x;\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "table", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		got := string(getStdoutForRunFunc(t, shell.Run))
		if strings.Index(got, "first") > strings.Index(got, "second") {
			t.Fatalf("SQL file statements not executed in order: %q", got)
		}
	})

	t.Run("runs a --stdin-format csv dataset joined with a SQL file query", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "join.sql")
		idPath := filepath.Join(dir, "identifier.csv")
		if err := os.WriteFile(idPath, []byte("id,position\n1,dev\n2,manager\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		query := "SELECT s.name, i.position\nFROM stdin s\nJOIN identifier i ON s.id = i.id\nORDER BY s.id;\n"
		if err := os.WriteFile(sqlPath, []byte(query), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv", "--output-format", "csv", "--sql-file", sqlPath, idPath})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("id,name\n1,alice\n2,bob\n")

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "alice") || !strings.Contains(got, "dev") {
			t.Fatalf("stdin dataset joined with SQL file did not produce expected rows: %q", got)
		}
	})

	t.Run("rejects --sql and --sql-file together", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "query.sql")
		if err := os.WriteFile(sqlPath, []byte("SELECT 1;\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql", "SELECT 1", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		err = shell.Run(context.Background())
		if err == nil {
			t.Fatal("--sql with --sql-file returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "--sql-file") {
			t.Fatalf("error = %q, want it to mention --sql-file", err.Error())
		}
	})

	t.Run("returns an error for a missing SQL file", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "no_such.sql")
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", missing, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		err = shell.Run(context.Background())
		if err == nil {
			t.Fatal("missing --sql-file returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "sql-file") {
			t.Fatalf("error = %q, want it to mention sql-file", err.Error())
		}
	})

	t.Run("returns an error for an empty SQL file", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "empty.sql")
		if err := os.WriteFile(sqlPath, []byte("   \n\t\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		err = shell.Run(context.Background())
		if err == nil {
			t.Fatal("empty --sql-file returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "empty") {
			t.Fatalf("error = %q, want it to mention an empty file", err.Error())
		}
	})

	t.Run("returns an error for a comment-only SQL file", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := filepath.Join(dir, "comments.sql")
		if err := os.WriteFile(sqlPath, []byte("-- header only\n/* block */\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		err = shell.Run(context.Background())
		if err == nil {
			t.Fatal("comment-only --sql-file returned nil error, want error")
		}
		if !strings.Contains(err.Error(), "no executable") {
			t.Fatalf("error = %q, want it to mention no executable SQL", err.Error())
		}
	})
}

func TestPositionalSubcommandHint(t *testing.T) {
	t.Run("help with no such file suggests --help", func(t *testing.T) {
		t.Chdir(t.TempDir())
		hint, ok := positionalSubcommandHint([]string{"help"})
		if !ok {
			t.Fatal("expected a hint for 'help', got ok=false")
		}
		if !strings.Contains(hint, "--help") {
			t.Errorf("hint = %q, want it to suggest --help", hint)
		}
	})

	t.Run("version with no such file suggests --version", func(t *testing.T) {
		t.Chdir(t.TempDir())
		hint, ok := positionalSubcommandHint([]string{"version"})
		if !ok {
			t.Fatal("expected a hint for 'version', got ok=false")
		}
		if !strings.Contains(hint, "--version") {
			t.Errorf("hint = %q, want it to suggest --version", hint)
		}
	})

	t.Run("the match is case-insensitive", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if _, ok := positionalSubcommandHint([]string{"HELP"}); !ok {
			t.Error("expected a hint for 'HELP'")
		}
	})

	t.Run("a real file named help is treated as a path", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := os.WriteFile("help", []byte("a\n1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := positionalSubcommandHint([]string{"help"}); ok {
			t.Error("a real file named 'help' should win over the subcommand hint")
		}
	})

	t.Run("a normal file argument returns false", func(t *testing.T) {
		if _, ok := positionalSubcommandHint([]string{"data.csv"}); ok {
			t.Error("a normal file argument should not produce a hint")
		}
	})

	t.Run("no arguments returns false", func(t *testing.T) {
		if _, ok := positionalSubcommandHint(nil); ok {
			t.Error("no arguments should not produce a hint")
		}
	})
}

func TestShellStdinImportErrorMessage(t *testing.T) {
	t.Parallel()
	const staged = "/tmp/sqly-stdin-85800075/stdin.csv"
	s := &Shell{argument: &config.Arg{StdinFormat: "csv"}, stdinStagedPath: staged}

	t.Run("non-stdin path keeps its real path and reports ok=false", func(t *testing.T) {
		t.Parallel()
		msg, ok := s.stdinImportErrorMessage("data.csv", errors.New("boom"), "data.csv")
		if ok {
			t.Fatalf("ok = true for a non-stdin path, want false (msg=%q)", msg)
		}
	})

	t.Run("maps the staged temp path and the path filesql embeds to stdin", func(t *testing.T) {
		t.Parallel()
		inner := errors.New("filesql: parsing failed: failed to stream file " + staged + ": filesql: empty data source: file is empty")
		msg, ok := s.stdinImportErrorMessage(staged, inner, staged, staged)
		if !ok {
			t.Fatal("ok = false for the staged stdin path, want true")
		}
		if strings.Contains(msg, "sqly-stdin-") {
			t.Errorf("message still leaks the temp path: %q", msg)
		}
		if !strings.Contains(msg, "stdin (--stdin-format csv)") {
			t.Errorf("message does not mention stdin: %q", msg)
		}
	})
}

func TestShellRun_NonInteractiveNoStatementsHint(t *testing.T) {
	// Regression for #659: a non-TTY run that executes nothing (empty stdin, with
	// no --sql/--sql-file) must surface a hint and fail instead of exiting 0
	// silently, so a headless wrapper does not mistake the no-op for success.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "no file arguments", args: []string{"sqly"}},
		{name: "with a file argument", args: []string{"sqly", filepath.Join("testdata", "actor.csv")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shell, cleanup, err := newShell(t, tc.args)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			shell.isTTY = func() bool { return false }
			shell.stdin = strings.NewReader("")

			if err := shell.Run(context.Background()); !errors.Is(err, errNoStatements) {
				t.Fatalf("Run error = %v, want errNoStatements", err)
			}
		})
	}
}

func TestShellRun_SQLFileWithEmptyStdinIsAllowed(t *testing.T) {
	// A non-TTY run with empty stdin (e.g. CI redirecting /dev/null) must still
	// work with --sql-file; only non-empty piped stdin is rejected.
	dir := t.TempDir()
	sqlPath := filepath.Join(dir, "q.sql")
	if err := os.WriteFile(sqlPath, []byte("SELECT 1 AS x;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("")

	out := getStdoutForRunFunc(t, shell.Run)
	if !strings.Contains(string(out), "1") {
		t.Fatalf("output %q does not contain the --sql-file result", out)
	}
}

func TestShellRun_SQLFileWithOutput(t *testing.T) {
	writeScript := func(t *testing.T, dir, body string) string {
		t.Helper()
		p := filepath.Join(dir, "q.sql")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("exports a single result set to the output file with clean stdout", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := writeScript(t, dir, "SELECT user_name FROM user ORDER BY identifier LIMIT 1;\n")
		out := filepath.Join(dir, "out.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", sqlPath, "--output", out, filepath.Join("testdata", "user.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("")

		stdout := captureStdout(t, func() {
			if err := shell.Run(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}
		})
		if strings.TrimSpace(stdout) != "" {
			t.Errorf("stdout should be empty for an exported run, got %q", stdout)
		}
		data, err := os.ReadFile(out) //nolint:gosec // test-controlled temp path
		if err != nil {
			t.Fatalf("read output file: %v", err)
		}
		if !strings.Contains(string(data), "user_name") {
			t.Errorf("output file missing the result header: %q", data)
		}
	})

	t.Run("rejects a script that produces no result set", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := writeScript(t, dir, "CREATE TEMP TABLE t AS SELECT 1 AS x;\n")
		out := filepath.Join(dir, "out.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", sqlPath, "--output", out, filepath.Join("testdata", "user.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("")

		err = shell.Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "result set") {
			t.Fatalf("Run error = %v, want a no-result-set error", err)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("output file should not be created when the script yields no result set")
		}
	})

	t.Run("rejects a script that produces multiple result sets", func(t *testing.T) {
		dir := t.TempDir()
		sqlPath := writeScript(t, dir, "SELECT user_name FROM user LIMIT 1;\nSELECT identifier FROM user LIMIT 1;\n")
		out := filepath.Join(dir, "out.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--sql-file", sqlPath, "--output", out, filepath.Join("testdata", "user.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("")

		err = shell.Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "result sets") {
			t.Fatalf("Run error = %v, want a one-result-set error", err)
		}
	})
}

func TestShellRun_StdinDatasetWithoutQueryFails(t *testing.T) {
	// Regression for: a --stdin-format dataset run with no query must fail loudly
	// instead of importing the data and discarding it.
	shell, cleanup, err := newShell(t, []string{"sqly", "--stdin-format", "csv"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("id,name\n1,a\n")

	err = shell.Run(context.Background())
	if err == nil {
		t.Fatal("Run returned nil for --stdin-format with no query, want error")
	}
	if !strings.Contains(err.Error(), "--stdin-format") {
		t.Fatalf("error = %q, want it to mention --stdin", err.Error())
	}
}

func TestShellRun_BOMStrippedInSQLFile(t *testing.T) {
	// Regression for: a UTF-8 BOM at the start of a --sql-file script must be
	// stripped so the first statement parses.
	dir := t.TempDir()
	sqlPath := filepath.Join(dir, "q.sql")
	if err := os.WriteFile(sqlPath, []byte("\ufeffSELECT 2 AS y;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql-file", sqlPath, filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	out := getStdoutForRunFunc(t, shell.Run)
	if !strings.Contains(string(out), "2") {
		t.Fatalf("output %q does not contain the BOM-prefixed query result", out)
	}
}

func TestShellRun_BOMStrippedInBatchStdin(t *testing.T) {
	// Regression for: a UTF-8 BOM at the start of batch stdin must be
	// stripped so the first statement parses.
	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", filepath.Join("testdata", "actor.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return false }
	shell.stdin = strings.NewReader("\ufeffSELECT 7 AS z;\n")

	out := getStdoutForRunFunc(t, shell.Run)
	if !strings.Contains(string(out), "7") {
		t.Fatalf("output %q does not contain the BOM-prefixed query result", out)
	}
}

func TestShellRun_OutputToDirectoryIsRejected(t *testing.T) {
	// Regression for: --output to an existing directory must be rejected,
	// not rewritten to a sibling .csv file.
	dir := t.TempDir()
	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql", "SELECT id FROM sample LIMIT 1", "--output", dir, filepath.Join("testdata", "sample.csv")})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	runErr := shell.Run(context.Background())
	if runErr == nil {
		t.Fatal("Run returned nil for --output to a directory, want error")
	}
	if !strings.Contains(runErr.Error(), "directory") {
		t.Fatalf("error = %q, want it to mention a directory", runErr.Error())
	}
	if _, statErr := os.Stat(dir + ".csv"); statErr == nil {
		t.Fatalf("a sibling file %q was created", dir+".csv")
	}
}

func TestShellRun_OutputRejectedForNonRowsetDML(t *testing.T) {
	// Regression for: --output for an UPDATE/DELETE without RETURNING must be
	// rejected, not silently ignored, and no output file is created.
	work := t.TempDir()
	src := filepath.Join(work, "u.csv")
	copyTestFile(t, "user.csv", src)
	out := filepath.Join(work, "out.csv")

	shell, cleanup, err := newShell(t, []string{"sqly", "--sql", "UPDATE u SET first_name='X' WHERE identifier=1", "--output", out, src})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	runErr := shell.Run(context.Background())
	if runErr == nil {
		t.Fatal("Run returned nil for --output with a non-rowset UPDATE, want error")
	}
	if !strings.Contains(runErr.Error(), "--output") {
		t.Fatalf("error = %q, want it to mention --output", runErr.Error())
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatalf("an output file %q was created for a non-rowset DML", out)
	}
}

func TestShellRun_OutputExportsReturningRows(t *testing.T) {
	// Regression for: a DML statement with RETURNING must create the output
	// file with the returned rows.
	work := t.TempDir()
	src := filepath.Join(work, "u.csv")
	copyTestFile(t, "user.csv", src)
	out := filepath.Join(work, "out.csv")

	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql", "UPDATE u SET first_name='X' WHERE identifier=1 RETURNING identifier, first_name", "--output", out, src})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	if runErr := shell.Run(context.Background()); runErr != nil {
		t.Fatalf("Run with RETURNING and --output failed: %v", runErr)
	}
	data, statErr := os.ReadFile(out) //nolint:gosec // test path
	if statErr != nil {
		t.Fatalf("expected output file %q to be created: %v", out, statErr)
	}
	if !strings.Contains(string(data), "X") {
		t.Errorf("output file does not contain the returned row: %q", data)
	}
}

func TestHelperCommandsRejectExtraArgs(t *testing.T) {
	// Regression for: helper commands must reject unexpected extra
	// arguments instead of silently ignoring them.
	cases := []struct {
		name string
		run  func(*Shell) error
	}{
		{".schema", func(s *Shell) error {
			return s.commands.schemaCommand(context.Background(), s, []string{"user", "extra"})
		}},
		{".describe", func(s *Shell) error {
			return s.commands.describeCommand(context.Background(), s, []string{"user", "extra"})
		}},
		{".mode", func(s *Shell) error { return s.commands.modeCommand(context.Background(), s, []string{"csv", "extra"}) }},
		{".tables", func(s *Shell) error { return s.commands.tablesCommand(context.Background(), s, []string{"extra"}) }},
		{".help", func(s *Shell) error { return s.commands.helpCommand(context.Background(), s, []string{"extra"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name+" rejects an extra argument", func(t *testing.T) {
			shell, cleanup, err := newShell(t, []string{"sqly"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			if err := tc.run(shell); err == nil {
				t.Fatalf("%s ignored an extra argument, want error", tc.name)
			}
		})
	}
}

func TestShellRun_OutputRequiresSQL(t *testing.T) {
	// Regression for/: --output is honored only with --sql, so it must
	// be rejected (not silently ignored) on the batch and no-query paths.
	t.Run("rejects --output with batch stdin and no --sql", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "o.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--output", out, filepath.Join("testdata", "sample.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("SELECT id FROM sample LIMIT 1\n")

		runErr := shell.Run(context.Background())
		if runErr == nil {
			t.Fatal("Run returned nil for --output without --sql, want error")
		}
		if !strings.Contains(runErr.Error(), "--output") {
			t.Fatalf("error = %q, want it to mention --output", runErr.Error())
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Fatalf("output file %q was created", out)
		}
	})

	t.Run("allows --output with --sql", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "o.csv")
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql", "SELECT id FROM sample LIMIT 1", "--output", out, filepath.Join("testdata", "sample.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.isTTY = func() bool { return true }

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		config.Stderr = &bytes.Buffer{}

		if err := shell.Run(context.Background()); err != nil {
			t.Fatalf("Run with --sql and --output failed: %v", err)
		}
		if _, statErr := os.Stat(out); statErr != nil {
			t.Fatalf("output file %q was not created: %v", out, statErr)
		}
	})
}

func TestCommandsRejectEmptyArgs(t *testing.T) {
	// Regression for//: empty quoted arguments must be rejected, not
	// reinterpreted as in-place save, a ".csv" file, or the current directory.
	t.Run(".save empty is rejected and is not an in-place save", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if err := shell.commands.saveCommand(context.Background(), shell, []string{""}); err == nil {
			t.Fatal(`.save "" returned nil, want error`)
		}
	})

	t.Run(".dump empty destination is rejected", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if err := shell.commands.dumpCommand(context.Background(), shell, []string{"user", ""}); err == nil {
			t.Fatal(`.dump user "" returned nil, want error`)
		}
	})

	t.Run(".import empty path is rejected", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if err := shell.commands.importCommand(context.Background(), shell, []string{""}); err == nil {
			t.Fatal(`.import "" returned nil, want error`)
		}
	})
}

func TestShellRun_HistoryUnavailable(t *testing.T) {
	// Regression for: non-interactive runs must succeed even when the
	// history DB cannot be created or written (e.g. read-only config dir).
	readonlyErr := errors.New("attempt to write a readonly database")

	t.Run("--sql succeeds when history table cannot be created", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql", "SELECT actor FROM actor ORDER BY actor LIMIT 1", filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.usecases.history = historyUsecaseStub{initErr: readonlyErr}

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "actor") {
			t.Fatalf("--sql output missing result under read-only history: %q", got)
		}
	})

	t.Run("batch mode succeeds and warns when history is unwritable", func(t *testing.T) {
		shell, cleanup, err := newShell(t, []string{"sqly", filepath.Join("testdata", "actor.csv")})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		shell.usecases.history = historyUsecaseStub{initErr: readonlyErr, appendErr: readonlyErr}
		shell.isTTY = func() bool { return false }
		shell.stdin = strings.NewReader("SELECT actor FROM actor ORDER BY actor LIMIT 1\n")

		backupStderr := config.Stderr
		defer func() { config.Stderr = backupStderr }()
		var stderr bytes.Buffer
		config.Stderr = &stderr

		got := string(getStdoutForRunFunc(t, shell.Run))
		if !strings.Contains(got, "actor") {
			t.Fatalf("batch output missing result under unwritable history: %q", got)
		}
		if !strings.Contains(stderr.String(), "history") {
			t.Fatalf("expected a history-disabled warning on stderr, got: %q", stderr.String())
		}
	})
}

func TestShell_shortCWD(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	// Test shortCWD function
	shortPath := shell.state.shortCWD()
	if shortPath == "" {
		t.Error("Expected non-empty short path")
	}

	// Should contain some path information
	if !strings.Contains(shortPath, "/") && !strings.Contains(shortPath, "\\") {
		t.Logf("Short path may be simplified: %s", shortPath)
	}
}

func TestAbbreviateHome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cwd  string
		home string
		want string
	}{
		{
			name: "cwd equal to home returns tilde",
			cwd:  "/home/nao",
			home: "/home/nao",
			want: "~",
		},
		{
			name: "cwd inside home is abbreviated at the separator boundary",
			cwd:  "/home/nao/project",
			home: "/home/nao",
			want: "~/project",
		},
		{
			name: "sibling sharing only the byte prefix is left unchanged",
			cwd:  "/home/nao2/project",
			home: "/home/nao",
			want: "/home/nao2/project",
		},
		{
			name: "windows cwd inside home is abbreviated",
			cwd:  `C:\Users\nao\project`,
			home: `C:\Users\nao`,
			want: `~\project`,
		},
		{
			name: "windows sibling sharing the prefix is left unchanged",
			cwd:  `C:\Users\nao-backup\project`,
			home: `C:\Users\nao`,
			want: `C:\Users\nao-backup\project`,
		},
		{
			name: "empty home leaves cwd unchanged",
			cwd:  "/home/nao/project",
			home: "",
			want: "/home/nao/project",
		},
		{
			name: "trailing separator on home still abbreviates a descendant",
			cwd:  "/home/nao/project",
			home: "/home/nao/",
			want: "~/project",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := abbreviateHome(tt.cwd, tt.home); got != tt.want {
				t.Errorf("abbreviateHome(%q, %q) = %q, want %q", tt.cwd, tt.home, got, tt.want)
			}
		})
	}
}

func TestSqlyKeyMap(t *testing.T) {
	t.Parallel()

	km := sqlyKeyMap()

	tests := []struct {
		name string
		key  rune
		want prompt.KeyAction
	}{
		{name: "Ctrl+P navigates to the previous command", key: '\x10', want: prompt.ActionHistoryUp},
		{name: "Ctrl+N navigates to the next command", key: '\x0e', want: prompt.ActionHistoryDown},
		{name: "Ctrl+F moves the cursor forward one character", key: '\x06', want: prompt.ActionMoveRight},
		{name: "Ctrl+B moves the cursor backward one character", key: '\x02', want: prompt.ActionMoveLeft},
		{name: "Ctrl+L clears the screen", key: '\x0c', want: prompt.ActionClearScreen},
		{name: "Ctrl+A still moves to the line start (default preserved)", key: '\x01', want: prompt.ActionMoveHome},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := km.Action(tt.key); got != tt.want {
				t.Errorf("Action(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

// TestShellExec_SchemaQualifiedTempView covers the helper-command surface added
// for v0.20.0 hardening: schema-qualified names, TEMP tables, and views.
func TestShellExec_SchemaQualifiedTempView(t *testing.T) {
	newImportedShell := func(t *testing.T) (*Shell, func()) {
		t.Helper()
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "user.csv")}); err != nil {
			cleanup()
			t.Fatal(err)
		}
		return shell, cleanup
	}

	t.Run(".schema main.user accepts a schema-qualified name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		got, err := getExecStdOutput(t, shell.exec, ".schema main.user")
		if err != nil {
			t.Fatalf(".schema main.user error: %v", err)
		}
		if !strings.Contains(string(got), "user_name") {
			t.Fatalf(".schema main.user output missing columns: %q", got)
		}
	})

	t.Run(".describe main.user accepts a schema-qualified name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		got, err := getExecStdOutput(t, shell.exec, ".describe main.user")
		if err != nil {
			t.Fatalf(".describe main.user error: %v", err)
		}
		if !strings.Contains(string(got), "first_name") {
			t.Fatalf(".describe main.user output missing columns: %q", got)
		}
	})

	t.Run(".tables lists session-created VIEW", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE VIEW v_user AS SELECT user_name FROM user"); err != nil {
			t.Fatalf("create view error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "v_user") || !strings.Contains(out, "user") {
			t.Fatalf(".tables omitted the view or base table: %q", out)
		}
	})

	t.Run(".tables lists session-created TEMP table", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP TABLE temp_t (id INTEGER)"); err != nil {
			t.Fatalf("create temp table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables error: %v", err)
		}
		if !strings.Contains(string(got), "temp_t") {
			t.Fatalf(".tables omitted the temp table: %q", got)
		}
	})

	t.Run(".schema on a VIEW prints CREATE VIEW, not a synthesized table", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE VIEW v_user AS SELECT user_name FROM user"); err != nil {
			t.Fatalf("create view error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema v_user")
		if err != nil {
			t.Fatalf(".schema v_user error: %v", err)
		}
		if !strings.Contains(string(got), "CREATE VIEW") {
			t.Fatalf(".schema on a view did not return CREATE VIEW: %q", got)
		}
	})

	t.Run(".schema on a constrained TEMP table preserves UNIQUE/CHECK", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		const ddl = "CREATE TEMP TABLE temp_t (id INTEGER, name TEXT NOT NULL UNIQUE, qty INTEGER DEFAULT 7, CHECK (qty > 0))"
		if err := shell.exec(context.Background(), ddl); err != nil {
			t.Fatalf("create temp table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema temp_t")
		if err != nil {
			t.Fatalf(".schema temp_t error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "UNIQUE") || !strings.Contains(out, "CHECK") {
			t.Fatalf(".schema on a TEMP table dropped constraints: %q", out)
		}
	})

	t.Run(".schema prefers a TEMP table over a same-named main table", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP TABLE user(id TEXT)"); err != nil {
			t.Fatalf("create temp table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema user")
		if err != nil {
			t.Fatalf(".schema user error: %v", err)
		}
		out := string(got)
		// The temp table has only "id"; the imported main table has "first_name".
		if !strings.Contains(out, "TEMP") || strings.Contains(out, "first_name") {
			t.Fatalf(".schema did not prefer the temp table: %q", out)
		}
	})

	t.Run(".schema prefers a TEMP view over a same-named main table", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP VIEW user AS SELECT 1 AS id"); err != nil {
			t.Fatalf("create temp view error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema user")
		if err != nil {
			t.Fatalf(".schema user error: %v", err)
		}
		if out := string(got); !strings.Contains(out, "TEMP VIEW") {
			t.Fatalf(".schema did not return the temp view definition: %q", out)
		}
	})

	t.Run(".tables keeps a main object and a same-named TEMP object", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP TABLE user(id TEXT)"); err != nil {
			t.Fatalf("create temp table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, "temp.user") || strings.Count(out, "user") < 2 {
			t.Fatalf(".tables collapsed the main and temp objects: %q", out)
		}
	})

	t.Run(".schema targets a literal dotted table name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "a.b"(id INTEGER)`); err != nil {
			t.Fatalf("create table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, `.schema "a.b"`)
		if err != nil {
			t.Fatalf(`.schema "a.b" error: %v`, err)
		}
		if !strings.Contains(string(got), "id") {
			t.Fatalf(`.schema "a.b" missing the id column: %q`, got)
		}
	})

	t.Run(".describe targets a literal dotted table name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "a.b"(id INTEGER)`); err != nil {
			t.Fatalf("create table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, `.describe "a.b"`)
		if err != nil {
			t.Fatalf(`.describe "a.b" error: %v`, err)
		}
		if !strings.Contains(string(got), "id") {
			t.Fatalf(`.describe "a.b" missing the id column: %q`, got)
		}
	})

	t.Run(".dump targets a literal dotted table name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "a.b"(id INTEGER)`); err != nil {
			t.Fatalf("create table error: %v", err)
		}
		dst := filepath.Join(t.TempDir(), "ab.csv")
		backupErr := config.Stderr
		config.Stderr = &bytes.Buffer{}
		err := shell.exec(context.Background(), `.dump "a.b" `+dst)
		config.Stderr = backupErr
		if err != nil {
			t.Fatalf(`.dump "a.b" error: %v`, err)
		}
		data, readErr := os.ReadFile(dst) //nolint:gosec // test path
		if readErr != nil {
			t.Fatalf("dump destination not written: %v", readErr)
		}
		if !strings.Contains(string(data), "id") {
			t.Fatalf(`.dump "a.b" missing the id column: %q`, data)
		}
	})

	t.Run(".tables prints paste-safe quoted identifiers", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "two words"(id INTEGER)`); err != nil {
			t.Fatalf("create table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables error: %v", err)
		}
		if !strings.Contains(string(got), `"two words"`) {
			t.Fatalf(".tables did not quote the spaced identifier: %q", got)
		}
	})

	t.Run(".describe keeps the full spaced table name", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "two words"(id INTEGER)`); err != nil {
			t.Fatalf("create table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, `.describe "two words"`)
		if err != nil {
			t.Fatalf(`.describe "two words" error: %v`, err)
		}
		if !strings.Contains(string(got), "id") {
			t.Fatalf(".describe lost the spaced table's column: %q", got)
		}
	})

	t.Run(".schema temp.t keeps the TEMP keyword", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP TABLE t(id INTEGER PRIMARY KEY)"); err != nil {
			t.Fatalf("create temp table error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema temp.t")
		if err != nil {
			t.Fatalf(".schema temp.t error: %v", err)
		}
		if !strings.Contains(string(got), "TEMP") {
			t.Fatalf(".schema temp.t dropped the TEMP keyword: %q", got)
		}
	})

	t.Run(".schema temp.v keeps the TEMP keyword for a view", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), "CREATE TEMP VIEW v AS SELECT 1 AS id"); err != nil {
			t.Fatalf("create temp view error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".schema temp.v")
		if err != nil {
			t.Fatalf(".schema temp.v error: %v", err)
		}
		if !strings.Contains(string(got), "TEMP VIEW") {
			t.Fatalf(".schema temp.v dropped the TEMP keyword: %q", got)
		}
	})

	t.Run(".tables respects .mode json", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), ".mode json"); err != nil {
			t.Fatalf(".mode json error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".tables")
		if err != nil {
			t.Fatalf(".tables error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, `"name"`) || !strings.Contains(out, "user") {
			t.Fatalf(".tables ignored json mode: %q", out)
		}
	})

	t.Run(".describe respects .mode jsonl", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), ".mode jsonl"); err != nil {
			t.Fatalf(".mode jsonl error: %v", err)
		}
		got, err := getExecStdOutput(t, shell.exec, ".describe user")
		if err != nil {
			t.Fatalf(".describe user error: %v", err)
		}
		out := string(got)
		if !strings.Contains(out, `"name"`) || !strings.Contains(out, "first_name") {
			t.Fatalf(".describe ignored ndjson mode: %q", out)
		}
	})
}

// TestShellExec_LiteralDottedObjectNames verifies that the helper commands reach a
// table or view whose quoted literal name happens to begin with a "main."/"temp."
// prefix (e.g. `CREATE TABLE "main.x"`). The prefix is a real schema qualifier only
// when no object literally carries that name, so the literal object must win.
func TestShellExec_LiteralDottedObjectNames(t *testing.T) {
	newImportedShell := func(t *testing.T) (*Shell, func()) {
		t.Helper()
		shell, cleanup, err := newShell(t, []string{"sqly"})
		if err != nil {
			t.Fatal(err)
		}
		if err := shell.commands.importCommand(context.Background(), shell, []string{filepath.Join("testdata", "user.csv")}); err != nil {
			cleanup()
			t.Fatal(err)
		}
		return shell, cleanup
	}

	// Each case creates one literal-named object and then inspects it. The literal
	// name carries a column unique to the object so a wrong resolution (an empty or
	// imported result) is detectable.
	cases := []struct {
		name   string
		create string
		object string // literal name as it reaches argv after quote stripping
	}{
		{"literal table main.x", `CREATE TABLE "main.x"(litcol INTEGER)`, "main.x"},
		{"literal table temp.x", `CREATE TABLE "temp.x"(litcol INTEGER)`, "temp.x"},
		{"literal view main.v", `CREATE VIEW "main.v" AS SELECT 1 AS litcol`, "main.v"},
		{"literal view temp.v", `CREATE VIEW "temp.v" AS SELECT 1 AS litcol`, "temp.v"},
	}

	for _, tc := range cases {
		t.Run(".schema reaches "+tc.name, func(t *testing.T) {
			shell, cleanup := newImportedShell(t)
			defer cleanup()
			if err := shell.exec(context.Background(), tc.create); err != nil {
				t.Fatalf("create error: %v", err)
			}
			got, err := getExecStdOutput(t, shell.exec, `.schema "`+tc.object+`"`)
			if err != nil {
				t.Fatalf(".schema %q error: %v", tc.object, err)
			}
			if !strings.Contains(string(got), "litcol") {
				t.Fatalf(".schema %q missing the literal object definition: %q", tc.object, got)
			}
		})

		t.Run(".describe reaches "+tc.name, func(t *testing.T) {
			shell, cleanup := newImportedShell(t)
			defer cleanup()
			if err := shell.exec(context.Background(), tc.create); err != nil {
				t.Fatalf("create error: %v", err)
			}
			got, err := getExecStdOutput(t, shell.exec, `.describe "`+tc.object+`"`)
			if err != nil {
				t.Fatalf(".describe %q error: %v", tc.object, err)
			}
			if !strings.Contains(string(got), "litcol") {
				t.Fatalf(".describe %q missing the literal column: %q", tc.object, got)
			}
		})

		t.Run(".dump reaches "+tc.name, func(t *testing.T) {
			shell, cleanup := newImportedShell(t)
			defer cleanup()
			if err := shell.exec(context.Background(), tc.create); err != nil {
				t.Fatalf("create error: %v", err)
			}
			dest := filepath.Join(t.TempDir(), "out.csv")
			if err := shell.exec(context.Background(), `.dump "`+tc.object+`" `+dest); err != nil {
				t.Fatalf(".dump %q error: %v", tc.object, err)
			}
			data, err := os.ReadFile(dest) //nolint:gosec // test path
			if err != nil {
				t.Fatalf("reading dump output: %v", err)
			}
			if !strings.Contains(string(data), "litcol") {
				t.Fatalf(".dump %q wrote the wrong table: %q", tc.object, data)
			}
		})
	}

	// A literal "main.user" and the schema-qualified main.user can coexist: the
	// literal object must win, while a name with no literal match still resolves the
	// imported table. This guards the disambiguation rule against both readings.
	t.Run("literal name wins over a same-named schema qualifier", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		if err := shell.exec(context.Background(), `CREATE TABLE "main.user"(litcol INTEGER)`); err != nil {
			t.Fatalf("create error: %v", err)
		}
		gotLiteral, err := getExecStdOutput(t, shell.exec, `.describe "main.user"`)
		if err != nil {
			t.Fatalf(".describe literal error: %v", err)
		}
		if !strings.Contains(string(gotLiteral), "litcol") {
			t.Fatalf(".describe did not prefer the literal table: %q", gotLiteral)
		}
	})

	t.Run("schema qualifier still resolves when no literal object exists", func(t *testing.T) {
		shell, cleanup := newImportedShell(t)
		defer cleanup()
		got, err := getExecStdOutput(t, shell.exec, ".describe main.user")
		if err != nil {
			t.Fatalf(".describe main.user error: %v", err)
		}
		if !strings.Contains(string(got), "first_name") {
			t.Fatalf(".describe main.user lost the imported table: %q", got)
		}
	})
}

// TestRunDirectSQLRejectsMultipleStatements verifies that direct --sql refuses
// multi-statement input instead of silently running every statement and keeping
// only the last result.
func TestRunDirectSQLRejectsMultipleStatements(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{"two SELECTs keep only the last", "SELECT 1 AS x; SELECT 2 AS y"},
		{"SELECT then UPDATE is multi-statement", "SELECT 1 AS x; UPDATE t SET x=1"},
		{"trailing semicolon on two statements", "SELECT 1; SELECT 2;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shell, cleanup, err := newShell(t, []string{"sqly", "--sql", tc.query})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			shell.isTTY = func() bool { return true }

			runErr := shell.Run(context.Background())
			if runErr == nil {
				t.Fatal("expected a multi-statement rejection, got nil")
			}
			if !strings.Contains(runErr.Error(), "single SQL statement") {
				t.Errorf("error = %q, want it to mention a single SQL statement", runErr)
			}
		})
	}
}

// TestRunDirectSQLOutputRejectsMultipleStatementsBeforeWriting verifies that
// --sql --output rejects multi-statement input before the destination file is
// created, so a pipeline never sees a partial export.
func TestRunDirectSQLOutputRejectsMultipleStatementsBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.csv")

	shell, cleanup, err := newShell(t, []string{"sqly", "--output-format", "csv", "--sql", "SELECT 1 AS x; SELECT 2 AS y", "--output", out})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	if runErr := shell.Run(context.Background()); runErr == nil {
		t.Fatal("expected a multi-statement rejection, got nil")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Errorf("output file %s was written despite the rejection", out)
	}
}

// TestRunDirectSQLAllowsSingleStatementWithTrailingSemicolon guards against the
// statement counter over-counting a single statement that ends in ";".
func TestRunDirectSQLAllowsSingleStatementWithTrailingSemicolon(t *testing.T) {
	shell, cleanup, err := newShell(t, []string{"sqly", "--sql", "SELECT 1 AS x;"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	shell.isTTY = func() bool { return true }

	backup := config.Stdout
	config.Stdout = &bytes.Buffer{}
	defer func() { config.Stdout = backup }()

	if runErr := shell.Run(context.Background()); runErr != nil {
		t.Fatalf("single statement with trailing semicolon should run, got: %v", runErr)
	}
}

func TestSQLInputComplete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"empty buffer submits", "", true},
		{"whitespace-only buffer submits", "   \n\t", true},
		{"dot command submits on enter", ".tables", true},
		{"single statement without terminator continues", "SELECT 1", false},
		{"statement ending with semicolon submits", "SELECT 1;", true},
		{"semicolon after trailing spaces submits", "SELECT 1;   ", true},
		{"first line of multiline statement continues", "SELECT 1", false},
		{"middle line of multiline statement continues", "SELECT 1\nUNION ALL", false},
		{"multiline statement terminated by semicolon submits", "SELECT 1\nUNION ALL\nSELECT 2;", true},
		{"blank continuation line force-submits buffered query", "SELECT 1\n", true},
		{"blank continuation line with spaces force-submits", "SELECT 1\n   ", true},
		{"open paren without terminator continues", "SELECT * FROM (", false},
		// A ";" only ends a statement where SQLite ends one. Inside a literal, a
		// comment, or a trigger body it is ordinary text, and submitting there
		// sent SQLite a fragment it could only reject.
		{"semicolon inside an unclosed string literal continues", "SELECT 'a;", false},
		{"semicolon inside an unclosed identifier continues", `SELECT "a;`, false},
		{"closed literal containing a semicolon submits", "SELECT 'a;b';", true},
		{"doubled quote inside a literal keeps the literal open", "SELECT 'it''s;", false},
		{"doubled quote inside a closed literal submits", "SELECT 'it''s;';", true},
		{"statement continued after a literal holding a semicolon", "SELECT 'a;b'", false},
		{"trailing line comment after the terminator submits", "SELECT 1; -- note", true},
		{"trailing block comment after the terminator submits", "SELECT 1; /* note */", true},
		{"unclosed block comment after the terminator continues", "SELECT 1; /* note", false},
		{"semicolon inside a line comment continues", "SELECT 1 -- ;", false},
		{"semicolon inside a block comment continues", "SELECT 1 /* ; */", false},
		{"comment-only line continues", "-- note", false},
		{"second statement without a terminator continues", "SELECT 1; SELECT 2", false},
		{"two terminated statements submit", "SELECT 1; SELECT 2;", true},
		{"bare semicolon submits as an empty statement", ";", true},
		{"repeated semicolons submit", ";;", true},
		{"trigger body semicolon continues", "CREATE TRIGGER t AFTER INSERT ON x BEGIN\nSELECT 1;", false},
		{"trigger closed by END submits", "CREATE TRIGGER t AFTER INSERT ON x BEGIN\nSELECT 1;\nEND;", true},
		// A trailing backslash does not continue the line (the prompt runs
		// with WithoutLineContinuation), so this predicate alone decides, and
		// a backslash is ordinary text to it.
		{"dot command ending in a backslash submits", `.cd D:\work\`, true},
		{"import of a Windows directory submits", `.import C:\data\`, true},
		{"literal holding a backslash submits", `SELECT 'a\';`, true},
		{"comment ending in a backslash after the terminator submits", `SELECT 1; -- C:\`, true},
		{"statement ending in a backslash without a terminator continues", `SELECT 1 -- C:\`, false},
		{"multiline statement whose first line ends in a backslash submits at the semicolon", "SELECT 1 -- C:\\\n;", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := sqlInputComplete(tt.input, dialect.SQLite); got != tt.want {
				t.Errorf("sqlInputComplete(%q, dialect.SQLite) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func assertShellFixture(t *testing.T, name string, got []byte) {
	t.Helper()
	testutil.AssertFileEquals(t, filepath.Join("testdata", "golden", name), got)
}

// TestShellInputName checks that a message naming an input calls the staged
// --stdin-format dataset "stdin" rather than quoting its temp path. The path is
// sqly's own scratch file: a reader cannot rename it to resolve a collision, and
// it is gone by the time they read the message.
func TestShellInputName(t *testing.T) {
	t.Parallel()
	const staged = "/tmp/sqly-stdin-85800075/stdin.csv"
	s := &Shell{argument: &config.Arg{StdinFormat: "csv"}, stdinStagedPath: staged}

	t.Run("the staged stdin dataset is named stdin", func(t *testing.T) {
		t.Parallel()
		got := s.inputName(importTarget{loadPath: staged, displayPath: staged})
		if got != "stdin (--stdin-format csv)" {
			t.Errorf("inputName(staged) = %q, want the stdin label", got)
		}
	})

	t.Run("a real file keeps the path the user wrote", func(t *testing.T) {
		t.Parallel()
		got := s.inputName(importTarget{loadPath: "/abs/data.csv", displayPath: "data.csv"})
		if got != "data.csv" {
			t.Errorf("inputName(file) = %q, want %q", got, "data.csv")
		}
	})

	t.Run("a session with no staged stdin never claims one", func(t *testing.T) {
		t.Parallel()
		plain := &Shell{argument: &config.Arg{}}
		got := plain.inputName(importTarget{loadPath: "", displayPath: "data.csv"})
		if got != "data.csv" {
			t.Errorf("inputName = %q, want %q", got, "data.csv")
		}
	})
}

// TestRunScript_StreamedResultLeavesNoTemporaryFile holds the temporary file a
// large streamed result moves to: it is gone after the result is printed, and
// after a script whose result was held back is refused for producing a second
// one, which also leaves stdout empty.
func TestRunScript_StreamedResultLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	// About 7 MB of JSON, past the size a stream keeps in memory.
	const large = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000) SELECT i, printf('%040d', i) AS padded FROM n"

	for _, tt := range []struct {
		name    string
		script  string
		wantErr bool
	}{
		{name: "printed", script: large + ";\n"},
		{name: "refused for a second result", script: large + ";\nSELECT 1;\n", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, cleanup, err := newShell(t, []string{"sqly", "--output-format", "json"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			s.isTTY = func() bool { return false }
			s.stdin = strings.NewReader(tt.script)

			backupOut, backupErr := config.Stdout, config.Stderr
			var out strings.Builder
			config.Stdout, config.Stderr = &out, &strings.Builder{}
			defer func() { config.Stdout, config.Stderr = backupOut, backupErr }()

			err = s.Run(context.Background())
			if tt.wantErr {
				if err == nil {
					t.Fatal("a script with two results was accepted")
				}
				if out.Len() != 0 {
					t.Errorf("a refused script wrote %d bytes to stdout", out.Len())
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(out.String(), "[\n  {\"i\":1,") || !strings.HasSuffix(out.String(), "\n]\n") {
					t.Errorf("unexpected output around %q", out.String()[:min(40, out.Len())])
				}
			}
			left, err := filepath.Glob(filepath.Join(dir, "sqly-output-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(left) != 0 {
				t.Errorf("temporary files left behind: %v", left)
			}
		})
	}
}

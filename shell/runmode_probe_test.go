package shell

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestProbeStdinClassifiesARedirectedFile checks what a redirected stdin is
// taken for, which decides whether sqly reads a script from it: a file with
// bytes in it, an empty file (nothing to run), and a descriptor that can no
// longer be examined. The answer is kept for the rest of the run.
func TestProbeStdinClassifiesARedirectedFile(t *testing.T) {
	t.Parallel()

	open := func(t *testing.T, content string) *os.File {
		t.Helper()
		path := filepath.Join(t.TempDir(), "stdin.sql")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path) //nolint:gosec // the test's own temp file
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}

	t.Run("full", func(t *testing.T) {
		t.Parallel()
		s := &Shell{isTTY: func() bool { return false }, stdin: open(t, "SELECT 1;\n"), stdout: io.Discard, stderr: io.Discard}
		if got := s.stdinKind(); got != stdinFile {
			t.Errorf("stdinKind() = %v, want stdinFile", got)
		}
		s.stdin = nil // the cached answer stands
		if got := s.stdinKind(); got != stdinFile {
			t.Errorf("second stdinKind() = %v, want the cached stdinFile", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		s := &Shell{isTTY: func() bool { return false }, stdin: open(t, ""), stdout: io.Discard, stderr: io.Discard}
		if got := s.stdinKind(); got != stdinEmpty {
			t.Errorf("stdinKind() = %v, want stdinEmpty", got)
		}
	})
	t.Run("closed", func(t *testing.T) {
		t.Parallel()
		f := open(t, "SELECT 1;\n")
		_ = f.Close()
		s := &Shell{isTTY: func() bool { return false }, stdin: f, stdout: io.Discard, stderr: io.Discard}
		if got := s.stdinKind(); got != stdinUnknown {
			t.Errorf("stdinKind() = %v, want stdinUnknown", got)
		}
	})
}

// TestRunModeNamesItself checks the words an error message uses for each mode
// and for where its work comes from.
func TestRunModeNamesItself(t *testing.T) {
	t.Parallel()

	for mode, want := range map[runMode][2]string{
		modeInteractiveShell: {"interactive shell", "the statement on the command line"},
		modeStdinScript:      {"stdin script", "the statement on the command line"},
		modeInlineSQL:        {flagSQL, "the statement on the command line"},
		modeSQLFile:          {flagSQLFile, "the statements in the file"},
		modeScriptFile:       {flagScript, "the script in the file"},
		modeInspect:          {flagInspect, "the files named on the command line"},
		runMode(99):          {"unknown", "the statement on the command line"},
	} {
		if got := [2]string{mode.String(), mode.source()}; got != want {
			t.Errorf("mode %d names itself %q, want %q", mode, got, want)
		}
	}
}

// TestStdinDrainedTellsAClosedEmptyPipeFromTheRest checks the one case in which
// an unread pipe earns no warning: its writer closed it with nothing in it. A
// pipe holding bytes, or one whose writer is still open, keeps the warning, and
// looking must not take the bytes a later reader of the same pipe expects.
func TestStdinDrainedTellsAClosedEmptyPipeFromTheRest(t *testing.T) {
	t.Parallel()

	pipe := func(t *testing.T) (*os.File, *os.File) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		return r, w
	}

	t.Run("closed and empty is drained", func(t *testing.T) {
		t.Parallel()
		r, w := pipe(t)
		_ = w.Close()
		if !stdinDrained(r, stdinDrainWait) {
			t.Error("stdinDrained() = false for a pipe closed with nothing in it")
		}
	})
	t.Run("closed with bytes is not drained and keeps them", func(t *testing.T) {
		t.Parallel()
		r, w := pipe(t)
		if _, err := w.WriteString("a,b\n"); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		if stdinDrained(r, stdinDrainWait) {
			t.Error("stdinDrained() = true for a pipe holding bytes")
		}
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "a,b\n" {
			t.Errorf("pipe holds %q after the probe, want %q", got, "a,b\n")
		}
	})
	t.Run("open writer is not drained", func(t *testing.T) {
		t.Parallel()
		r, _ := pipe(t)
		if stdinDrained(r, time.Millisecond) {
			t.Error("stdinDrained() = true while the writer is still open")
		}
	})
	t.Run("a regular file is not a drained pipe", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "empty")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path) //nolint:gosec // the test's own temp file
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		_ = stdinDrained(f, time.Millisecond) // must return, whatever it answers
	})
}

// TestStdinPipeDrainedAnswersFalseWhenItCannotLook covers the inputs the probe
// cannot examine: a reader that is not a descriptor, and a descriptor that is
// already closed. Both keep the warning.
func TestStdinPipeDrainedAnswersFalseWhenItCannotLook(t *testing.T) {
	t.Parallel()

	t.Run("not a descriptor", func(t *testing.T) {
		t.Parallel()
		s := &Shell{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
		if s.stdinPipeDrained() {
			t.Error("stdinPipeDrained() = true for a reader that is not a file")
		}
	})
	t.Run("closed descriptor", func(t *testing.T) {
		t.Parallel()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		_ = r.Close()
		if stdinDrained(r, time.Millisecond) {
			t.Error("stdinDrained() = true for a closed descriptor")
		}
	})
	t.Run("a closed empty pipe on stdin", func(t *testing.T) {
		t.Parallel()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		_ = w.Close()
		s := &Shell{stdin: r, stdout: io.Discard, stderr: io.Discard}
		if !s.stdinPipeDrained() {
			t.Error("stdinPipeDrained() = false for a pipe closed with nothing in it")
		}
	})
}

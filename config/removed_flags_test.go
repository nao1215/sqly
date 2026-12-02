package config

import (
	"errors"
	"strings"
	"testing"
)

// TestWithRemovedFlagHintLeavesOtherErrorsAlone checks that only an unknown
// flag sqly used to have gets the extra line: any other parse error, and an
// unknown flag sqly never had, come back unchanged.
func TestWithRemovedFlagHintLeavesOtherErrorsAlone(t *testing.T) {
	t.Parallel()

	t.Run("an error that is not an unknown flag", func(t *testing.T) {
		t.Parallel()
		err := errors.New("flag needs an argument: --sql")
		if got := withRemovedFlagHint(err); got != err { //nolint:errorlint // identity is the point: the same error must come back
			t.Errorf("withRemovedFlagHint() = %v, want the error unchanged", got)
		}
	})
	t.Run("an unknown flag sqly never had", func(t *testing.T) {
		t.Parallel()
		_, err := NewArg([]string{"sqly", "--no-such-flag"})
		if err == nil || strings.Contains(err.Error(), "was removed") {
			t.Errorf("NewArg() error = %v, want an unknown-flag error with no hint", err)
		}
	})
	t.Run("a shorthand letter written as a long flag", func(t *testing.T) {
		t.Parallel()
		_, err := NewArg([]string{"sqly", "--c"})
		if err == nil || strings.Contains(err.Error(), "was removed") {
			t.Errorf("NewArg() error = %v, want no hint: --c was never a flag", err)
		}
	})
	t.Run("a removed long flag given a value", func(t *testing.T) {
		t.Parallel()
		_, err := NewArg([]string{"sqly", "--sheet=Sheet1"})
		if err == nil || !strings.HasSuffix(err.Error(), "\n--sheet was removed in v1.0.0; "+hintSheet) {
			t.Errorf("NewArg() error = %v, want the --sheet hint", err)
		}
	})
}

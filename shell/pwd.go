package shell

import (
	"context"
	"fmt"
	"os"
)

// pwdCommand print current working directory.
func (c CommandList) pwdCommand(_ context.Context, s *Shell, argv []string) error {
	if len(argv) > 0 {
		return &invocationError{Err: fmt.Errorf(".pwd takes no arguments, got %d", len(argv))}
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	fmt.Fprintln(s.stdout, dir)
	return nil
}

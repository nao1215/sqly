package shell

import (
	"bytes"
	"errors"
	"math/rand"
	"strings"
	"testing"
	"testing/quick"
)

func TestCRLFWriter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{name: "a lone LF becomes CRLF", writes: []string{"a\nb\n"}, want: "a\r\nb\r\n"},
		{name: "an existing CRLF is left as it is", writes: []string{"a\r\nb\r\n"}, want: "a\r\nb\r\n"},
		{name: "text without a newline passes through unchanged", writes: []string{"abc"}, want: "abc"},
		{name: "an empty write writes nothing", writes: []string{""}, want: ""},
		{name: "a CR at the end of one write pairs with an LF opening the next", writes: []string{"a\r", "\nb"}, want: "a\r\nb"},
		{name: "an LF opening a write after plain text gets its own CR", writes: []string{"a", "\nb"}, want: "a\r\nb"},
		{name: "consecutive LFs each get a CR", writes: []string{"\n\n"}, want: "\r\n\r\n"},
		{name: "an escape sequence passes through byte for byte", writes: []string{"\x1b[H\x1b[2J\x1b[3J"}, want: "\x1b[H\x1b[2J\x1b[3J"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			w := &crlfWriter{w: &out}
			for _, s := range tt.writes {
				n, err := w.Write([]byte(s))
				if err != nil {
					t.Fatalf("Write(%q) error = %v", s, err)
				}
				if n != len(s) {
					t.Errorf("Write(%q) = %d, want %d: the caller must see its whole input accepted", s, n, len(s))
				}
			}
			if got := out.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

func TestCRLFWriterReportsTheUnderlyingError(t *testing.T) {
	t.Parallel()

	want := errors.New("disk full")
	w := &crlfWriter{w: failingWriter{err: want}}
	n, err := w.Write([]byte("a\n"))
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
	if n != 0 {
		t.Errorf("n = %d, want 0 when nothing reached the writer", n)
	}
}

// TestCRLFWriterProperties checks the translation against random input split
// into random writes: removing the added CRs gives back the input, every LF in
// the output follows a CR, and how the input was split does not change the
// bytes that come out.
func TestCRLFWriterProperties(t *testing.T) {
	t.Parallel()

	property := func(raw []byte, cuts []uint8) bool {
		// Arbitrary bytes are rarely CR or LF, so map them onto an alphabet
		// where the two the writer cares about are common.
		data := make([]byte, len(raw))
		for i, b := range raw {
			data[i] = "a\r\n"[b%3]
		}
		var whole bytes.Buffer
		if _, err := (&crlfWriter{w: &whole}).Write(data); err != nil {
			return false
		}

		var split bytes.Buffer
		w := &crlfWriter{w: &split}
		rest := data
		for _, c := range cuts {
			if len(rest) == 0 {
				break
			}
			n := int(c) % (len(rest) + 1)
			if _, err := w.Write(rest[:n]); err != nil {
				return false
			}
			rest = rest[n:]
		}
		if _, err := w.Write(rest); err != nil {
			return false
		}

		if !bytes.Equal(whole.Bytes(), split.Bytes()) {
			return false
		}
		out := whole.Bytes()
		for i, b := range out {
			if b == '\n' && (i == 0 || out[i-1] != '\r') {
				return false
			}
		}
		// Undo the translation: every CR the writer added sits right before an
		// LF that had none in the input.
		undone := strings.ReplaceAll(string(out), "\r\n", "\n")
		return undone == strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	cfg := &quick.Config{MaxCount: 500, Rand: rand.New(rand.NewSource(1))} //nolint:gosec // deterministic test input
	if err := quick.Check(property, cfg); err != nil {
		t.Error(err)
	}
}

// Questions to the user, and reading answers so that Ctrl-C ends the wait.
//
// Caspian asks only on a terminal ([terminalFile]); elsewhere a command says what the user can do
// instead, so scripts never wait. Caspian catches Ctrl-C (see interrupts in main.go), so a plain
// read would go on waiting for a line; these reads return the context's error instead, and a
// hidden read restores the terminal's echo.
//
// Key responsibilities:
//
//   - Terminal: whether the command's input or output is a terminal ([terminalFile]).
//   - Questions: a yes or no question, with the answer that Enter gives ([askYesNo]).
//   - Reads: a line, or a hidden one such as a secret, that end on Ctrl-C.

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// terminalFile returns v as a file when it is a terminal: the command's input
// before a question, or its output to fit the terminal's width.
func terminalFile(v any) (*os.File, bool) {
	f, ok := v.(*os.File)
	return f, ok && term.IsTerminal(int(f.Fd()))
}

// askYesNo writes question with [y/N] or [Y/n] after it, and reads the answer
// from in; an empty answer, or the end of in, means defaultYes.
func askYesNo(ctx context.Context, in io.Reader, out io.Writer, question string, defaultYes bool) (bool, error) {
	hint := "[y/N]"
	if defaultYes {
		hint = "[Y/n]"
	}
	_, _ = fmt.Fprintf(out, "%s %s ", question, hint)
	answer, err := readLine(ctx, in)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "":
		return defaultYes, nil
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// readLine reads one line from in, with its end, or until in ends; it returns
// ctx's error when ctx ends first (Ctrl-C).
func readLine(ctx context.Context, in io.Reader) (string, error) {
	return untilDone(ctx, func() (string, error) {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return line, nil
	})
}

// readHidden reads one line from the terminal fd without showing it; it
// returns ctx's error when ctx ends first (Ctrl-C). The terminal's echo,
// which the read turns off, is restored by run in main.go.
func readHidden(ctx context.Context, fd int) (string, error) {
	return untilDone(ctx, func() (string, error) {
		value, err := term.ReadPassword(fd)
		return string(value), err
	})
}

// untilDone returns what read returns, or ctx's error when ctx ends first.
// The read then goes on in the background until the command ends, which it
// is about to.
func untilDone(ctx context.Context, read func() (string, error)) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := read()
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

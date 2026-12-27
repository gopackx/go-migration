package commands

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// confirm prompts the user with the given message and reads a response from
// the provided reader. It returns true if the user enters "y" or "yes"
// (case-insensitive), and false for any other input.
func confirm(in io.Reader, out io.Writer, message string) (bool, error) {
	fmt.Fprintf(out, "%s [y/N]: ", message)

	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err == io.EOF && line == "" {
		return false, fmt.Errorf("no answer: the input is not interactive; use --force to run without confirmation")
	}
	if err != nil && err != io.EOF {
		return false, err
	}

	input := strings.TrimSpace(strings.ToLower(line))
	return input == "y" || input == "yes", nil
}

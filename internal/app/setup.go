package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	nbconnect "github.com/steffaine/nb-connect"
)

type setupFile struct {
	label    string
	path     string
	contents []byte
	mode     os.FileMode
}

func configSetupFile(path string) setupFile {
	return setupFile{label: "config", path: path, contents: nbconnect.ExampleConfig, mode: 0o644}
}

func credentialsSetupFile(path string) setupFile {
	return setupFile{label: "credentials", path: path, contents: nbconnect.ExampleCredentials, mode: 0o600}
}

func isTerminal(input io.Reader) bool {
	file, ok := input.(*os.File)
	return ok && term.IsTerminal(file.Fd())
}

// offerExampleFiles asks to create any of the given files that do not exist and
// reports whether it created them. It does nothing without an interactive input,
// leaving the normal load errors to scripts.
func offerExampleFiles(command *cobra.Command, interactive func(io.Reader) bool, files ...setupFile) (bool, error) {
	if interactive == nil || !interactive(command.InOrStdin()) {
		return false, nil
	}
	var missing []setupFile
	for _, file := range files {
		if _, err := os.Stat(file.path); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, file)
		}
	}
	if len(missing) == 0 {
		return false, nil
	}

	output := command.ErrOrStderr()
	for _, file := range missing {
		fmt.Fprintf(output, "The %s file was not found: %s\n", file.label, file.path)
	}
	noun := "file"
	if len(missing) > 1 {
		noun = "files"
	}
	fmt.Fprintf(output, "Create the example %s now? [y/N] ", noun)
	answer, err := bufio.NewReader(command.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
	default:
		return false, nil
	}

	for _, file := range missing {
		if err := writeNewFile(file); err != nil {
			return false, fmt.Errorf("create example %s file: %w", file.label, err)
		}
		fmt.Fprintf(output, "Created %s\n", file.path)
	}
	fmt.Fprintln(output, "Replace the example values, then run nbcon again.")
	return true, nil
}

// runSetup handles --setup. The request is explicit, so it asks even when the
// input is not a terminal.
func runSetup(command *cobra.Command, files ...setupFile) error {
	for _, file := range files {
		switch _, err := os.Stat(file.path); {
		case err == nil:
			fmt.Fprintf(command.ErrOrStderr(), "The %s file already exists: %s\n", file.label, file.path)
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("check %s file: %w", file.label, err)
		}
	}
	_, err := offerExampleFiles(command, func(io.Reader) bool { return true }, files...)
	return err
}

// writeNewFile never overwrites an existing file.
func writeNewFile(file setupFile) error {
	if err := os.MkdirAll(filepath.Dir(file.path), 0o700); err != nil {
		return err
	}
	handle, err := os.OpenFile(file.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, file.mode)
	if err != nil {
		return err
	}
	_, err = handle.Write(file.contents)
	return errors.Join(err, handle.Close())
}

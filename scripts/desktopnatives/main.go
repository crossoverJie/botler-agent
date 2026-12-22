// Command desktopnatives stages the native terminal runtime beside a desktop build.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/plugins/terminal"
)

func main() {
	out := flag.String("out", ".", "directory containing the desktop executable")
	flag.Parse()

	source, err := terminal.LibraryPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "desktopnatives: %v\n", err)
		os.Exit(1)
	}
	if err := stage(source, *out); err != nil {
		fmt.Fprintf(os.Stderr, "desktopnatives: %v\n", err)
		os.Exit(1)
	}
}

func stage(source, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	destination := filepath.Join(out, filepath.Base(source))
	sourceAbs, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	destinationAbs, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	if sourceAbs == destinationAbs {
		return nil
	}

	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()

	temp, err := os.CreateTemp(out, ".desktopnatives-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	if _, err := io.Copy(temp, input); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(0o755); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, destination); err != nil {
		return err
	}
	fmt.Printf("staged %s\n", destination)
	return nil
}

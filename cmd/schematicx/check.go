package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/schematicx/schematicx/internal/definition"
)

const examplesDir = "examples"

func check(folders []string, stdout, stderr io.Writer, logger *slog.Logger) int {
	if len(folders) == 0 {
		entries, err := os.ReadDir(examplesDir)
		if err != nil {
			fmt.Fprintf(stderr, "list examples: %v\n", err)
			return 1
		}
		for _, entry := range entries {
			if entry.IsDir() {
				folders = append(folders, filepath.Join(examplesDir, entry.Name()))
			}
		}
	}
	code := 0
	for _, folder := range folders {
		logger.Debug("reading definition", "folder", folder)
		def, err := definition.Read(folder)
		if err != nil {
			printDefinitionError(stderr, folder, err)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "ok %s\n", folder)
		fmt.Fprintf(stdout, "labels %s:\n", folder)
		for _, label := range definition.LabelNames(def) {
			fmt.Fprintf(stdout, "  %s\n", label)
		}
	}
	return code
}

// printDefinitionError writes each problem from definition.Read on its own line, with its file joined to folder.
func printDefinitionError(w io.Writer, folder string, err error) {
	var problems definition.Problems
	if !errors.As(err, &problems) {
		fmt.Fprintln(w, err)
		return
	}
	for _, p := range problems {
		p.File = filepath.Join(folder, filepath.FromSlash(p.File))
		fmt.Fprintln(w, p)
	}
}

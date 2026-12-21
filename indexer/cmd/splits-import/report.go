package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/pk910/splits-explorer/indexer/dump/importer"
)

// writeReport stores an import report next to each other as text and JSON.
// path may end in .txt or .json or have no extension.
func writeReport(path string, report *importer.Report) error {
	base := strings.TrimSuffix(strings.TrimSuffix(path, ".txt"), ".json")

	text, err := os.Create(base + ".txt")
	if err != nil {
		return fmt.Errorf("write report: %w", err)
	}

	if err := report.WriteText(text); err != nil {
		_ = text.Close()

		return fmt.Errorf("write report: %w", err)
	}

	if err := text.Close(); err != nil {
		return fmt.Errorf("write report: %w", err)
	}

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}

	if err := os.WriteFile(base+".json", encoded, 0o644); err != nil {
		return fmt.Errorf("write report: %w", err)
	}

	return nil
}

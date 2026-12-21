package importer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
)

const (
	chainColumn     = "_gs_chain"
	rangeColumn     = "block_range"
	blockColumn     = "block"
	splitMarker     = "split.json"
	tableFileSuffix = ".copy"

	// tableTransactions is the one table that is not imported: it only held
	// scratch data while the Splits indexer processed a transaction.
	tableTransactions = "transactions"
	reasonNotImported = "table is not imported"
)

// activityColumns names, per table, the column that holds the time of an
// activity on the chain.
var activityColumns = map[string]string{
	"accounts":       "latest_activity",
	"account_events": "timestamp",
}

// splitStats is what the first pass learns about the dump.
type splitStats struct {
	// Rows counts the rows per chain and table.
	Rows map[string]map[string]int64 `json:"rows"`
	// MaxBlock is the highest block any row of a chain mentions.
	MaxBlock map[string]uint64 `json:"maxBlock"`
	// MaxTime is the latest activity of a chain: the highest Unix time in
	// accounts.latest_activity and account_events.timestamp.
	MaxTime map[string]uint64 `json:"maxTime"`
	// Total is the number of rows read.
	Total int64 `json:"total"`
}

type tableWriter struct {
	file *os.File
	buf  *bufio.Writer
}

// splitDump is the first pass: it distributes the rows of the COPY stream
// into one file per chain and table under dir, each a COPY block of its own.
// Tables arrive in table order, not chain order, so this is what lets the
// second pass work one chain at a time.
func splitDump(ctx context.Context, input io.Reader, dir string, statsOnly bool) (*splitStats, error) {
	stats := &splitStats{
		Rows:     make(map[string]map[string]int64, 16),
		MaxBlock: make(map[string]uint64, 16),
		MaxTime:  make(map[string]uint64, 16),
	}

	reader := pgdump.NewReader(input)
	writers := make(map[string]*tableWriter, 64)

	closeAll := func() error {
		var first error

		for _, writer := range writers {
			if _, err := writer.buf.WriteString(pgdump.Terminator + "\n"); err != nil && first == nil {
				first = err
			}

			if err := writer.buf.Flush(); err != nil && first == nil {
				first = err
			}

			if err := writer.file.Close(); err != nil && first == nil {
				first = err
			}
		}

		writers = make(map[string]*tableWriter, 64)

		return first
	}

	defer func() { _ = closeAll() }()

	var (
		current  *pgdump.Table
		chainIdx int
		rangeIdx int
		blockIdx int
		timeIdx  int
	)

	for count := 0; ; count++ {
		if count%65536 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}

		table, line, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("importer: read dump: %w", err)
		}

		if table != current {
			// One table is finished: its files can be closed.
			if err := closeAll(); err != nil {
				return nil, fmt.Errorf("importer: write table file: %w", err)
			}

			current = table

			var ok bool

			if chainIdx, ok = table.Index(chainColumn); !ok {
				return nil, fmt.Errorf("importer: table %s has no %s column", table.Name, chainColumn)
			}

			if rangeIdx, ok = table.Index(rangeColumn); !ok {
				rangeIdx = -1
			}

			if blockIdx, ok = table.Index(blockColumn); !ok {
				blockIdx = -1
			}

			timeIdx = -1

			for name, column := range activityColumns {
				if table.Name == name {
					if timeIdx, ok = table.Index(column); !ok {
						timeIdx = -1
					}
				}
			}
		}

		chainRaw, ok := pgdump.RawField(line, chainIdx)
		if !ok {
			return nil, fmt.Errorf("importer: line %d: row of %s is too short", reader.Line, table.Name)
		}

		chainName := string(chainRaw)
		stats.Total++

		perTable := stats.Rows[chainName]
		if perTable == nil {
			perTable = make(map[string]int64, 40)
			stats.Rows[chainName] = perTable
		}

		perTable[table.Name]++

		if block := highestBlock(line, rangeIdx, blockIdx); block > stats.MaxBlock[chainName] {
			stats.MaxBlock[chainName] = block
		}

		if timeIdx >= 0 {
			if raw, ok := pgdump.RawField(line, timeIdx); ok {
				if at, err := strconv.ParseUint(string(raw), 10, 64); err == nil && at > stats.MaxTime[chainName] {
					stats.MaxTime[chainName] = at
				}
			}
		}

		if statsOnly || table.Name == tableTransactions {
			continue
		}

		writer := writers[chainName]
		if writer == nil {
			if writer, err = openTableFile(dir, chainName, table); err != nil {
				return nil, err
			}

			writers[chainName] = writer
		}

		if _, err := writer.buf.Write(line); err != nil {
			return nil, fmt.Errorf("importer: write table file: %w", err)
		}

		if err := writer.buf.WriteByte('\n'); err != nil {
			return nil, fmt.Errorf("importer: write table file: %w", err)
		}
	}

	if err := closeAll(); err != nil {
		return nil, fmt.Errorf("importer: write table file: %w", err)
	}

	if statsOnly {
		return stats, nil
	}

	marker, err := json.Marshal(stats)
	if err != nil {
		return nil, fmt.Errorf("importer: encode split statistics: %w", err)
	}

	if err := os.WriteFile(filepath.Join(dir, splitMarker), marker, 0o644); err != nil {
		return nil, fmt.Errorf("importer: write split marker: %w", err)
	}

	return stats, nil
}

// loadSplit returns the statistics of a finished first pass found in dir.
func loadSplit(dir string) (*splitStats, error) {
	data, err := os.ReadFile(filepath.Join(dir, splitMarker))
	if err != nil {
		return nil, err
	}

	stats := &splitStats{}
	if err := json.Unmarshal(data, stats); err != nil {
		return nil, fmt.Errorf("importer: split marker: %w", err)
	}

	return stats, nil
}

func openTableFile(dir, chainName string, table *pgdump.Table) (*tableWriter, error) {
	chainDir := filepath.Join(dir, chainName)
	if err := os.MkdirAll(chainDir, 0o755); err != nil {
		return nil, fmt.Errorf("importer: create work directory: %w", err)
	}

	file, err := os.Create(filepath.Join(chainDir, table.Name+tableFileSuffix))
	if err != nil {
		return nil, fmt.Errorf("importer: create table file: %w", err)
	}

	writer := &tableWriter{file: file, buf: bufio.NewWriterSize(file, 1<<20)}

	if _, err := writer.buf.WriteString(table.Header() + "\n"); err != nil {
		_ = file.Close()

		return nil, fmt.Errorf("importer: write table file: %w", err)
	}

	return writer, nil
}

// highestBlock returns the highest block number a row mentions in its
// block_range or block column. Fields that do not parse count as zero; the
// second pass reports them.
func highestBlock(line []byte, rangeIdx, blockIdx int) uint64 {
	var highest uint64

	if blockIdx >= 0 {
		if raw, ok := pgdump.RawField(line, blockIdx); ok {
			if value, err := strconv.ParseUint(string(raw), 10, 64); err == nil {
				highest = value
			}
		}
	}

	if rangeIdx >= 0 {
		raw, ok := pgdump.RawField(line, rangeIdx)
		if !ok {
			return highest
		}

		raw = bytes.Trim(raw, "[)")

		for _, part := range bytes.Split(raw, []byte(",")) {
			if value, err := strconv.ParseUint(string(part), 10, 64); err == nil && value > highest {
				highest = value
			}
		}
	}

	return highest
}

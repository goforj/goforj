package files

import (
	"fmt"
	"strings"
)

// DefaultMarker is the marker used for generated Atlas guideline blocks.
const DefaultMarker = "goforj-atlas"

// Block returns a generated marker block for content.
func Block(marker string, content string) string {
	marker = normalizeMarker(marker)
	content = strings.TrimSpace(content)
	if content != "" {
		content += "\n"
	}
	return "<!-- " + marker + ":start -->\n" + content + "<!-- " + marker + ":end -->"
}

// UpdateMarkerBlock changes complete, standalone marker pairs and preserves surrounding native instructions.
func UpdateMarkerBlock(existing, marker, generated string, selected bool) (string, error) {
	blocks, err := markerBlocks(existing, marker)
	if err != nil {
		return existing, err
	}
	newline := "\n"
	if first := strings.IndexByte(existing, '\n'); first > 0 && existing[first-1] == '\r' {
		newline = "\r\n"
	}
	block := strings.ReplaceAll(Block(marker, generated), "\n", newline)
	if len(blocks) == 0 {
		if !selected {
			return existing, nil
		}
		prefix := existing
		if prefix != "" {
			if !strings.HasSuffix(prefix, newline) {
				prefix += newline
			}
			prefix += newline
		}
		return prefix + block + newline, nil
	}
	// Edit from the end so offsets still refer to the original file when duplicates are removed.
	for i := len(blocks) - 1; i >= 0; i-- {
		at := blocks[i]
		prefix, suffix := existing[:at.from], existing[at.to:]
		if selected && i == 0 {
			ending := ""
			if strings.HasSuffix(existing[at.from:at.to], "\n") {
				ending = newline
			}
			existing = prefix + block + ending + suffix
			continue
		}
		if strings.HasSuffix(prefix, newline+newline) {
			prefix = strings.TrimSuffix(prefix, newline)
		} else if prefix == "" {
			suffix = strings.TrimPrefix(suffix, newline)
		}
		existing = prefix + suffix
	}
	return existing, nil
}

// HasMarkerBlock reports whether native instructions contain complete Atlas-owned guidance.
func HasMarkerBlock(existing, marker string) (bool, error) {
	blocks, err := markerBlocks(existing, marker)
	return len(blocks) > 0, err
}

type markerSpan struct{ from, to int }

// markerBlocks locates the exact lines owned by Atlas and rejects ambiguous edits.
func markerBlocks(existing, marker string) ([]markerSpan, error) {
	marker = normalizeMarker(marker)
	start, end := "<!-- "+marker+":start -->", "<!-- "+marker+":end -->"
	var blocks []markerSpan
	opening, offset := -1, 0
	for line := range strings.SplitAfterSeq(existing, "\n") {
		switch strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") {
		case start:
			if opening >= 0 {
				return nil, fmt.Errorf("nested %s start marker", marker)
			}
			opening = offset
		case end:
			if opening < 0 {
				return nil, fmt.Errorf("unmatched %s end marker", marker)
			}
			blocks = append(blocks, markerSpan{opening, offset + len(line)})
			opening = -1
		}
		offset += len(line)
	}
	if opening >= 0 {
		return nil, fmt.Errorf("missing %s end marker", marker)
	}
	return blocks, nil
}

// normalizeMarker centralizes the default marker so callers can pass an empty marker safely.
func normalizeMarker(marker string) string {
	if strings.TrimSpace(marker) == "" {
		return DefaultMarker
	}
	return strings.TrimSpace(marker)
}

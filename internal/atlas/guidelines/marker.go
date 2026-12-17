package guidelines

import (
	_ "embed"
	"fmt"
	"strings"
)

// Marker is the marker used for generated Atlas guideline blocks.
const Marker = "goforj-atlas"

// Block returns a generated marker block for content.
func Block(content string) string {
	content = strings.TrimSpace(content)
	if content != "" {
		content += "\n"
	}
	return "<!-- " + Marker + ":start -->\n" + content + "<!-- " + Marker + ":end -->"
}

// UpdateMarkerBlock changes complete, standalone marker pairs and preserves surrounding native instructions.
func UpdateMarkerBlock(existing, generated string, selected bool) (string, error) {
	blocks, err := markerBlocks(existing, Marker)
	if err != nil {
		return existing, err
	}
	newline := "\n"
	if first := strings.IndexByte(existing, '\n'); first > 0 && existing[first-1] == '\r' {
		newline = "\r\n"
	}
	block := strings.ReplaceAll(Block(generated), "\n", newline)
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
func HasMarkerBlock(existing string) (bool, error) {
	blocks, err := markerBlocks(existing, Marker)
	return len(blocks) > 0, err
}

type markerSpan struct{ from, to int }

// markerBlocks locates the exact lines owned by Atlas and rejects ambiguous edits.
func markerBlocks(existing, marker string) ([]markerSpan, error) {
	start, end := "<!-- "+marker+":start -->", "<!-- "+marker+":end -->"
	var blocks []markerSpan
	opening, offset := -1, 0
	for line := range strings.SplitAfterSeq(existing, "\n") {
		switch strings.TrimSpace(line) {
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

//go:embed discovery.md
var discoveryText string

// DiscoveryBlock replaces all complete discovery sections with at most one current copy.
func DiscoveryBlock(existing string, remove bool) (string, bool, error) {
	const marker = "goforj-atlas-discovery"
	block := "<!-- " + marker + ":start -->\n" + strings.TrimSpace(strings.ReplaceAll(discoveryText, "\r\n", "\n")) + "\n<!-- " + marker + ":end -->\n"
	spans, err := markerBlocks(existing, marker)
	if err != nil {
		return existing, false, err
	}
	replacement := block
	if strings.Contains(existing, "\r\n") {
		replacement = strings.ReplaceAll(block, "\n", "\r\n")
	}
	if len(spans) == 0 {
		if remove {
			return existing, false, nil
		}
		// Keep YAML front matter at the start of native instruction files.
		offset := 0
		if strings.HasPrefix(existing, "---\n") || strings.HasPrefix(existing, "---\r\n") {
			for line := range strings.SplitAfterSeq(existing, "\n") {
				closing := offset > 0 && strings.TrimSpace(line) == "---"
				offset += len(line)
				if closing && strings.HasSuffix(line, "\n") {
					return existing[:offset] + replacement + existing[offset:], false, nil
				}
			}
			return existing, false, fmt.Errorf("cannot safely insert discovery after front matter")
		}
		return replacement + existing, false, nil
	}
	for i := len(spans) - 1; i >= 0; i-- {
		span := spans[i]
		insert := ""
		if i == 0 && !remove {
			insert = replacement
		}
		existing = existing[:span.from] + insert + existing[span.to:]
	}
	return existing, true, nil
}

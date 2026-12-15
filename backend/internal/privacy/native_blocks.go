package privacy

import (
	"strings"

	"github.com/tidwall/gjson"
)

// A Chat content array is a single field for scanning and matching. Keep its
// decoded byte boundaries so the outbound array retains the original shape.
type chatBlocks struct {
	text string
	ends []int
}

func (n *nativeRequest) chatBlocks(v gjson.Result) (chatBlocks, error) {
	if !v.IsArray() {
		return chatBlocks{}, ErrUnsupported
	}
	var b chatBlocks
	var text strings.Builder
	valid := true
	v.ForEach(func(_, part gjson.Result) bool {
		// Count the object, type and text even for empty blocks. Concatenating
		// for one scan must not bypass the global request complexity limit.
		n.nodes += 3
		m, err := object(part)
		if n.nodes > maxNativeNodes || err != nil || len(m) != 2 || m["type"].Str != "text" || m["text"].Type != gjson.String {
			valid = false
			return false
		}
		text.WriteString(m["text"].Str)
		b.ends = append(b.ends, text.Len())
		return true
	})
	if !valid || text.Len() == 0 {
		return chatBlocks{}, ErrUnsupported
	}
	var err error
	b.text, err = n.scan(text.String())
	return b, err
}

type chatTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (b chatBlocks) mask(r *nativeMatcher) ([]chatTextBlock, error) {
	// Boundaries before a match move by the previous length change. A boundary
	// inside it moves to the marker's end, keeping the whole marker in the
	// first affected block and leaving fully covered later blocks empty.
	next, shift := 0, 0
	advance := func(start, end, maskedEnd int) {
		for next < len(b.ends) && b.ends[next] <= end {
			if b.ends[next] <= start {
				b.ends[next] += shift
			} else {
				b.ends[next] = maskedEnd
			}
			next++
		}
		shift = maskedEnd - end
	}
	masked, err := r.maskText(b.text, false, advance)
	if err != nil {
		return nil, err
	}
	advance(len(b.text), len(b.text), len(masked))
	blocks := make([]chatTextBlock, len(b.ends))
	start := 0
	for i, end := range b.ends {
		blocks[i] = chatTextBlock{Type: "text", Text: masked[start:end]}
		start = end
	}
	return blocks, nil
}

package privacy

import (
	"strings"

	"github.com/tidwall/gjson"
)

// Keep each original block (including its cache_control), but scan and mask
// consecutive text as one field. Tool blocks delimit independent runs.
type claudeBlocks struct {
	blocks []any
	runs   map[int]chatBlocks
}

func (n *nativeRequest) claudeBlocks(item string, v gjson.Result, depth int) (claudeBlocks, error) {
	b := claudeBlocks{runs: make(map[int]chatBlocks)}
	var text strings.Builder
	var ends []int
	var err error
	flush := func() {
		if len(ends) == 0 {
			return
		}
		var joined string
		joined, err = n.scan(text.String())
		b.runs[len(b.blocks)-len(ends)] = chatBlocks{text: joined, ends: ends}
		text.Reset()
		ends = nil
	}
	v.ForEach(func(_, child gjson.Result) bool {
		var value any
		value, err = n.read(item, child, depth+1)
		if err != nil {
			return false
		}
		if s, ok := value.(map[string]any)["text"].(string); ok {
			text.WriteString(s)
			ends = append(ends, text.Len())
		} else {
			flush()
		}
		b.blocks = append(b.blocks, value)
		return err == nil
	})
	if err == nil {
		flush()
	}
	if len(b.blocks) == 0 && err == nil {
		err = ErrUnsupported
	}
	return b, err
}

func (b claudeBlocks) mask(r *nativeMatcher) ([]any, error) {
	for i := 0; i < len(b.blocks); {
		if run, ok := b.runs[i]; ok {
			// A spanning marker stays whole in the first affected block.
			parts, err := run.mask(r)
			if err != nil {
				return nil, err
			}
			for _, part := range parts {
				b.blocks[i].(map[string]any)["text"] = part.Text
				i++
			}
			continue
		}
		value, err := maskNative(b.blocks[i], r)
		if err != nil {
			return nil, err
		}
		b.blocks[i] = value
		i++
	}
	return b.blocks, nil
}

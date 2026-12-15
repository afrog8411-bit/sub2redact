// Adapted from github.com/yetone/magpie/internal/imgmask.
// Copyright (c) 2026 yetone. MIT license, see ../../LICENSE.

package imgmask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

func command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "tesseract", args...)
	cmd.Env = []string{"OMP_THREAD_LIMIT=1", "LC_ALL=C"}
	return cmd
}

func Available() bool {
	if dir := ppDir(); dir != "" {
		_, err := ppFiles(context.Background(), dir)
		return err == nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := command(ctx, "--list-langs").Output()
	if err != nil {
		return false
	}
	langs := strings.Fields(string(out))
	return slices.Contains(langs, "eng") && slices.Contains(langs, "chi_sim")
}

func read(ctx context.Context, img *image.RGBA) ([]Line, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir := ppDir(); dir != "" {
		return ppRead(ctx, dir, img)
	}
	var in bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&in, img); err != nil {
		return nil, err
	}
	cmd := command(ctx, "stdin", "stdout", "-l", "eng+chi_sim", "tsv")
	cmd.Stdin = &in
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Tesseract can continue with just one language when the other fails.
	if err != nil || strings.Contains(stderr.String(), "Failed loading language") || strings.Contains(stderr.String(), "Error opening data file") {
		return nil, errors.New("tesseract failed")
	}
	if !bytes.HasPrefix(out, []byte("level\tpage_num\t")) {
		return nil, errors.New("invalid OCR response")
	}
	return tsvLines(out)
}

// tsvLines are the lines in Tesseract's TSV: a row a word (level 5), its
// line told by its page, block, paragraph and line numbers.
func tsvLines(tsv []byte) ([]Line, error) {
	var lines []Line
	last := ""
	for i, row := range strings.Split(string(tsv), "\n") {
		f := strings.Split(strings.TrimRight(row, "\r"), "\t")
		if i == 0 || f[0] != "5" {
			continue
		}
		if len(f) < 12 {
			return nil, fmt.Errorf("tesseract: incomplete row %d", i)
		}

		n := make([]int, 10)
		for j := range n {
			v, err := strconv.Atoi(f[j])
			if err != nil {
				return nil, fmt.Errorf("tesseract: invalid row %d", i)
			}
			n[j] = v
		}
		text := strings.TrimSpace(strings.Join(f[11:], "\t"))
		if text == "" {
			continue
		}
		key := strings.Join(f[1:5], ".")
		if key != last || len(lines) == 0 {
			lines = append(lines, nil)
			last = key
		}
		l := &lines[len(lines)-1]
		*l = append(*l, Word{Text: text, Box: image.Rect(n[6], n[7], n[6]+n[8], n[7]+n[9]), Space: len(*l) > 0 && spaced((*l)[len(*l)-1].Text, text)})
	}
	return lines, nil
}

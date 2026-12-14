package guard

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// readVerified validates the exact heap bytes consumed by the parser.
func readVerified(path string) ([]byte, error) {
	name := filepath.Base(path)
	var size int
	var digest string
	switch name {
	case "tokenizer.json":
		size, digest = 1502881, "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4"
	case "model_int8.onnx":
		size, digest = 330781, "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a"
	case "model_int8.onnx_data":
		size, digest = 37124608, "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067"
	default:
		return nil, fmt.Errorf("unexpected Guard file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(size) {
		return nil, fmt.Errorf("invalid Guard file size for %s", name)
	}
	b := make([]byte, size)
	if _, err = io.ReadFull(f, b); err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != digest {
		return nil, fmt.Errorf("Guard SHA256 mismatch for %s", name)
	}
	return b, nil
}

package privacy

import (
	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGuardRejectsTamperedModel(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tokenizer.json"), make([]byte, 1502881), 0600); err != nil {
		t.Fatal(err)
	}
	if detect, err := LoadModel(dir); detect != nil || err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatal("expected checksum rejection")
	}
}

func TestGuardFailures(t *testing.T) {
	detect := guardDetector(func(text string) []magpie.Span {
		if text == "panic" {
			panic(text)
		}
		return []magpie.Span{{Label: "email", End: 1}, {Label: "common_secret"}}
	})
	for text, want := range map[string]error{"panic": ErrUnavailable, strings.Repeat("x", maxGuardText+1): ErrUnavailable, "blocked": ErrBlocked} {
		if got, err := detect(text); got != nil || err != want {
			t.Fatal("guard failed open")
		}
	}
}

func TestGuardCapacity(t *testing.T) {
	var detect func(string) ([]string, error)
	detect = guardDetector(func(text string) []magpie.Span {
		if len(text) == 0 {
			t.Fatal("third call admitted")
		}
		_, err := detect(text[1:])
		if len(text) == 1 && err != ErrUnavailable {
			t.Fatal("capacity failure")
		}
		return nil
	})
	if _, err := detect("12"); err != nil {
		t.Fatal(err)
	}
}

func TestGuardRealModel(t *testing.T) {
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		t.Skip("set ASTRLINK_TEST_DIR to the local model directory")
	}
	detect, err := LoadModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"联系人：张三，电话 13800138000，邮箱 zhangsan@example.com。", []string{"张三", "13800138000", "zhangsan@example.com"}},
		{"收件地址：北京市海淀区中关村大街1号", []string{"北京市海淀区中关村大街1号"}},
	} {
		got, err := detect(tc.text)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("expected %d exact matches, got %d (error %v)", len(tc.want), len(got), err)
		}
	}
	if got, err := detect("API key: sk-" + strings.Repeat("Sample12", 6)); err != ErrBlocked || got != nil {
		t.Fatal("synthetic secret did not block")
	}
}

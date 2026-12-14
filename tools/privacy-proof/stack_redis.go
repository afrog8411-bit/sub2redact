// Disposable loopback Redis for stack_smoke.py. EOF closes the server.
package main

import (
	"bufio"
	"fmt"
	"github.com/alicebob/miniredis/v2"
	"os"
	"strings"
)

func main() {
	s := miniredis.NewMiniRedis()
	if err := s.StartAddr("127.0.0.1:0"); err != nil {
		panic(err)
	}
	defer s.Close()
	fmt.Println(s.Port())
	miniredis.DumpMaxLineLen = 16 << 20
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		data := s.Dump()
		fmt.Println(len(data) > 0 && !strings.Contains(data, scanner.Text()) && !strings.Contains(data, "fixme!"))
	}
}

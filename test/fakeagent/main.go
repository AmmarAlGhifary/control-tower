// Command fakeagent stands in for an agent TUI in end-to-end tests. It shows a prompt, logs every
// input line to the file given as its first argument ("IN: <line>"), runs "!<cmd>" through sh and
// logs its output ("OUT: <line>"), and "busy <seconds>" animates a spinner so the screen keeps changing.
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: fakeagent <logfile>")
		os.Exit(2)
	}
	logf, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	logLine := func(prefix, s string) { _, _ = fmt.Fprintf(logf, "%s: %s\n", prefix, s) }

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	fmt.Print("> ")
	for in.Scan() {
		line := in.Text()
		logLine("IN", line)
		switch {
		case strings.HasPrefix(line, "!"):
			out, _ := exec.Command("sh", "-c", line[1:]).CombinedOutput()
			for _, l := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
				logLine("OUT", l)
				fmt.Println(l)
			}
		case strings.HasPrefix(line, "busy "):
			secs, _ := strconv.ParseFloat(strings.TrimPrefix(line, "busy "), 64)
			for end := time.Now().Add(time.Duration(secs * float64(time.Second))); time.Now().Before(end); {
				fmt.Printf("\rworking %d", time.Now().UnixMilli())
				time.Sleep(50 * time.Millisecond)
			}
			fmt.Println()
		}
		fmt.Print("> ")
	}
}

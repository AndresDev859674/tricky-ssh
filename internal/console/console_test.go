package console

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExecuteCommand(t *testing.T) {
	var out bytes.Buffer
	c := New(&out)
	c.Register(Command{
		Name:    "echo",
		Usage:   "<text>",
		Summary: "print text",
		Run: func(args []string) {
			c.Printf("[echo] %s", strings.Join(args, " "))
		},
	})

	got := c.Execute("echo", []string{"hello", "world"})
	if !strings.Contains(got, "[echo] hello world") {
		t.Fatalf("Execute output = %q", got)
	}
	if out.Len() != 0 {
		t.Fatalf("command output leaked to the terminal: %q", out.String())
	}
}

func TestExecuteAlias(t *testing.T) {
	c := New(nil)
	c.Register(Command{
		Name:    "approve",
		Aliases: []string{"ok"},
		Run: func(args []string) {
			c.Printf("approved %s", strings.Join(args, " "))
		},
	})

	if got := c.Execute("OK", []string{"abc"}); !strings.Contains(got, "approved abc") {
		t.Fatalf("alias output = %q", got)
	}
}

func TestExecuteUnknownCommand(t *testing.T) {
	c := New(nil)
	if got := c.Execute("nope", nil); !strings.Contains(got, `unknown command "nope"`) {
		t.Fatalf("unknown command output = %q", got)
	}
}

func TestPrintfWritesThroughWithoutTerminal(t *testing.T) {
	var out bytes.Buffer
	c := New(&out)
	c.Printf("plain %s", "text")
	if !strings.Contains(out.String(), "plain text\n") {
		t.Fatalf("Printf output = %q", out.String())
	}
}

func TestForwardLogs(t *testing.T) {
	var out bytes.Buffer
	c := New(&out)

	stop := c.ForwardLogs()
	defer stop()

	fmt.Fprintln(os.Stderr, "first log line")
	fmt.Fprintln(os.Stderr, "second log line")
	stop()
	stop() // idempotent

	got := out.String()
	if !strings.Contains(got, "first log line\n") || !strings.Contains(got, "second log line\n") {
		t.Fatalf("forwarded output = %q", got)
	}
}

func TestCommandSnapshot(t *testing.T) {
	c := New(nil)
	c.Register(Command{
		Name:    "List",
		Aliases: []string{"ls"},
		Usage:   "  <filter> ",
		Summary: "  list things ",
		Run:     func([]string) {},
	})

	c.mu.Lock()
	snapshot := c.commandSnapshotLocked()
	c.mu.Unlock()

	if len(snapshot) != 1 {
		t.Fatalf("snapshot length = %d", len(snapshot))
	}
	if snapshot[0].Name != "list" || snapshot[0].Usage != "<filter>" || snapshot[0].Summary != "list things" {
		t.Fatalf("snapshot = %+v", snapshot[0])
	}
	if len(snapshot[0].Aliases) != 1 || snapshot[0].Aliases[0] != "ls" {
		t.Fatalf("aliases = %v", snapshot[0].Aliases)
	}
}

func TestEmbeddedPerlScript(t *testing.T) {
	if !bytes.HasPrefix(consoleScript, []byte("#!/usr/bin/env perl")) {
		t.Fatalf("embedded console script does not start with a perl shebang")
	}
}

func TestPerlScriptCompiles(t *testing.T) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("perl is not installed")
	}

	path := filepath.Join(t.TempDir(), "console.pl")
	if err := os.WriteFile(path, consoleScript, 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	if output, err := exec.Command(perl, "-c", path).CombinedOutput(); err != nil {
		t.Fatalf("perl -c: %v\n%s", err, output)
	}
}

func TestChildEnvReplacesToken(t *testing.T) {
	t.Setenv("TRICKY_CONSOLE_TOKEN", "old-token")

	env := childEnv("new-token")
	seen := 0
	for _, item := range env {
		if strings.HasPrefix(item, "TRICKY_CONSOLE_TOKEN=") {
			seen++
			if item != "TRICKY_CONSOLE_TOKEN=new-token" {
				t.Fatalf("token entry = %q", item)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("token entries = %d", seen)
	}
}

func TestPerlConsoleBridge(t *testing.T) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("perl is not installed")
	}
	if err := exec.Command(perl, "-MJSON::PP", "-e", "1").Run(); err != nil {
		t.Skip("perl JSON::PP is not installed")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	address := listener.Addr().(*net.TCPAddr)

	const token = "console-test-token"
	scriptPath := filepath.Join(t.TempDir(), "console.pl")
	if err := os.WriteFile(scriptPath, consoleScript, 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}

	command := exec.Command(perl, scriptPath,
		"--host", address.IP.String(),
		"--port", strconv.Itoa(address.Port),
		"--interactive", "false",
	)
	command.Env = childEnv(token)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatalf("start perl: %v", err)
	}
	var waitErr error
	waitDone := make(chan struct{})
	go func() {
		waitErr = command.Wait()
		close(waitDone)
	}()
	defer func() {
		select {
		case <-waitDone:
		default:
			_ = command.Process.Kill()
			<-waitDone
		}
	}()

	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatalf("accept: %v\n%s", err, output.String())
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)

	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read hello: %v\n%s", err, output.String())
	}
	var hello wireMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &hello); err != nil {
		t.Fatalf("decode hello %q: %v", line, err)
	}
	if hello.Type != "hello" || hello.Token != token {
		t.Fatalf("hello = %+v", hello)
	}

	if err := json.NewEncoder(conn).Encode(wireMessage{
		Type: "init",
		Commands: []wireCommand{{
			Name:    "echo",
			Usage:   "<text>",
			Summary: "print text",
		}},
	}); err != nil {
		t.Fatalf("write init: %v", err)
	}
	if _, err := stdin.Write([]byte(":echo hi\n:help\n")); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	_ = stdin.Close()

	var commandMessage wireMessage
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read command: %v\n%s", err, output.String())
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &commandMessage); err != nil {
			t.Fatalf("decode message %q: %v", line, err)
		}
		if commandMessage.Type == "command" {
			break
		}
	}
	if commandMessage.Name != "echo" || len(commandMessage.Args) != 1 || commandMessage.Args[0] != "hi" {
		t.Fatalf("command = %+v", commandMessage)
	}
	if err := json.NewEncoder(conn).Encode(wireMessage{
		Type:   "result",
		ID:     commandMessage.ID,
		Output: "[echo] hi\n",
	}); err != nil {
		t.Fatalf("write result: %v", err)
	}
	if err := json.NewEncoder(conn).Encode(wireMessage{Type: "shutdown"}); err != nil {
		t.Fatalf("write shutdown: %v", err)
	}

	select {
	case <-waitDone:
		if waitErr != nil {
			t.Fatalf("perl exited: %v\n%s", waitErr, output.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("perl did not exit\n%s", output.String())
	}

	if !strings.Contains(output.String(), "[echo] hi") {
		t.Fatalf("console output missing command result:\n%s", output.String())
	}
	if !strings.Contains(output.String(), ":help") {
		t.Fatalf("console output missing help text:\n%s", output.String())
	}
}

// Package console hosts the live command terminal that runs beside the server.
// The terminal UI itself is implemented in Perl (console.pl); this package
// embeds that script, starts it, and bridges its commands back to Go so
// features can continue to register handlers in-process.
package console

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed console.pl
var consoleScript []byte

// Command is one named entry in the console. Usage contains only the
// arguments, so a command called "approve" with Usage "<id>" is displayed as
// ":approve <id>".
type Command struct {
	Name    string
	Aliases []string
	Usage   string
	Summary string
	Run     func(args []string)
}

// Console starts the Perl terminal and executes commands registered by the Go
// server. It is safe to print to from other goroutines.
type Console struct {
	out   io.Writer
	outMu sync.Mutex

	mu       sync.Mutex
	commands map[string]Command
	aliases  map[string]string
	order    []string

	conn    net.Conn
	ready   bool
	capture *bytes.Buffer

	runMu   sync.Mutex
	writeMu sync.Mutex
}

// New creates a console that writes to out.
func New(out io.Writer) *Console {
	if out == nil {
		out = io.Discard
	}
	return &Console{
		out:      out,
		commands: make(map[string]Command),
		aliases:  make(map[string]string),
	}
}

// Register adds or replaces a command. Names and aliases are case-insensitive.
func (c *Console) Register(command Command) {
	name := normalizeName(command.Name)
	if name == "" || command.Run == nil {
		return
	}
	command.Name = name
	command.Usage = strings.TrimSpace(command.Usage)
	command.Summary = strings.TrimSpace(command.Summary)

	c.mu.Lock()
	if _, exists := c.commands[name]; !exists {
		c.order = append(c.order, name)
	}
	c.commands[name] = command
	for _, alias := range command.Aliases {
		alias = normalizeName(alias)
		if alias == "" || alias == name {
			continue
		}
		c.aliases[alias] = name
	}
	ready := c.ready && c.conn != nil
	snapshot := c.commandSnapshotLocked()
	c.mu.Unlock()

	if ready {
		_ = c.send(wireMessage{Type: "commands", Commands: snapshot})
	}
}

// Printf writes a line to the console. While a command handler is running, the
// text becomes part of that command's result; otherwise it is an asynchronous
// notification shown by the Perl terminal.
func (c *Console) Printf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	c.mu.Lock()
	if c.capture != nil {
		c.capture.WriteString(text)
		c.mu.Unlock()
		return
	}
	ready := c.ready && c.conn != nil
	c.mu.Unlock()

	if !ready {
		// The Perl terminal is not running, or has not connected yet. Keep the
		// output visible instead of dropping it.
		c.outMu.Lock()
		_, _ = io.WriteString(c.out, text)
		c.outMu.Unlock()
		return
	}

	_ = c.send(wireMessage{Type: "notify", Text: text})
}

// ForwardLogs sends everything written to the process standard error through
// the console until the returned stop function is called. While command mode is
// open the Perl terminal clears the prompt, prints each line above it, and
// redraws the prompt, so log output no longer overwrites what is being typed.
//
// The returned function is idempotent and drains any buffered lines before it
// returns.
func (c *Console) ForwardLogs() func() {
	reader, writer, err := os.Pipe()
	if err != nil {
		return func() {}
	}

	previous := os.Stderr
	os.Stderr = writer

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			c.Printf("%s", scanner.Text())
		}
		// If a line exceeded the buffer, keep draining so a writer can never
		// block on a full pipe once the scanner stops.
		_, _ = io.Copy(io.Discard, reader)
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			os.Stderr = previous
			_ = writer.Close()
			<-done
			_ = reader.Close()
		})
	}
}

// Run starts the Perl terminal and serves its command requests until ctx is
// cancelled or the terminal exits. When interactive is true, the Perl script
// puts its stdin into cbreak mode and a single ":" opens command mode.
func (c *Console) Run(ctx context.Context, in io.Reader, interactive bool) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		c.fail("Perl was not found; the server console is disabled (install perl)")
		return
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		c.fail("cannot start the console bridge: %v", err)
		return
	}
	defer listener.Close()

	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		c.fail("cannot start the console bridge: unexpected listener address")
		return
	}
	token, err := randomToken()
	if err != nil {
		c.fail("cannot start the console bridge: %v", err)
		return
	}
	scriptPath, removeScript, err := writeScript()
	if err != nil {
		c.fail("cannot prepare the console terminal: %v", err)
		return
	}
	defer removeScript()

	command := exec.Command(perl, scriptPath,
		"--host", address.IP.String(),
		"--port", strconv.Itoa(address.Port),
		"--interactive", strconv.FormatBool(interactive),
	)
	// Keep the token out of the process command line: argv is world-readable on
	// many systems, while the child's environment is only visible to its owner.
	command.Env = childEnv(token)
	command.Stdin = in
	command.Stdout = c.out
	command.Stderr = c.out
	if err := command.Start(); err != nil {
		c.fail("cannot start the console terminal: %v", err)
		return
	}

	done := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(done)
	}()
	defer func() {
		c.disconnect()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			if command.Process != nil {
				_ = command.Process.Kill()
			}
			<-done
		}
	}()

	type acceptResult struct {
		conn net.Conn
		err  error
	}
	accepted := make(chan acceptResult, 1)
	go func() {
		conn, err := listener.Accept()
		accepted <- acceptResult{conn: conn, err: err}
	}()

	var conn net.Conn
	select {
	case <-ctx.Done():
		return
	case <-done:
		return
	case result := <-accepted:
		if result.err != nil {
			return
		}
		conn = result.conn
	}
	_ = listener.Close()
	defer conn.Close()

	// The first line is the handshake. It carries the random token so another
	// local process cannot drive the console bridge.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	var hello wireMessage
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &hello) != nil ||
		hello.Type != "hello" ||
		subtle.ConstantTimeCompare([]byte(hello.Token), []byte(token)) != 1 {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	c.mu.Lock()
	c.conn = conn
	c.ready = false
	snapshot := c.commandSnapshotLocked()
	c.mu.Unlock()

	if err := c.send(wireMessage{Type: "init", Interactive: interactive, Commands: snapshot}); err != nil {
		return
	}

	c.mu.Lock()
	c.ready = true
	c.mu.Unlock()

	type incoming struct {
		message wireMessage
		err     error
	}
	messages := make(chan incoming, 16)
	go func() {
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var message wireMessage
			if json.Unmarshal(scanner.Bytes(), &message) != nil {
				continue
			}
			select {
			case messages <- incoming{message: message}:
			case <-ctx.Done():
				return
			}
		}
		select {
		case messages <- incoming{err: scanner.Err()}:
		case <-ctx.Done():
		}
	}()

	for {
		select {
		case <-ctx.Done():
			_ = c.send(wireMessage{Type: "shutdown"})
			return
		case <-done:
			return
		case item := <-messages:
			if item.err != nil {
				return
			}
			switch item.message.Type {
			case "command":
				c.runCommand(item.message.ID, item.message.Name, item.message.Args)
			case "shutdown":
				return
			}
		}
	}
}

func (c *Console) runCommand(id int, name string, args []string) {
	_ = c.send(wireMessage{Type: "result", ID: id, Output: c.Execute(name, args)})
}

// Execute runs a registered command and returns everything it printed. It is
// used by the terminal bridge and by tests; built-in terminal commands such as
// help and exit live in console.pl.
func (c *Console) Execute(name string, args []string) string {
	c.mu.Lock()
	command, ok := c.lookupLocked(name)
	c.mu.Unlock()
	if !ok {
		return fmt.Sprintf("[console] unknown command %q (try: help)\n", name)
	}

	c.runMu.Lock()
	defer c.runMu.Unlock()

	capture := &bytes.Buffer{}
	c.mu.Lock()
	c.capture = capture
	c.mu.Unlock()

	command.Run(args)

	c.mu.Lock()
	output := capture.String()
	c.capture = nil
	c.mu.Unlock()
	return output
}

func (c *Console) send(message wireMessage) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("console: not connected")
	}
	_, err = conn.Write(data)
	return err
}

func (c *Console) disconnect() {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.ready = false
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (c *Console) fail(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	c.outMu.Lock()
	fmt.Fprintf(c.out, "[console] %s", text)
	c.outMu.Unlock()
}

func (c *Console) commandSnapshotLocked() []wireCommand {
	commands := make([]wireCommand, 0, len(c.order))
	for _, name := range c.order {
		command, ok := c.commands[name]
		if !ok {
			continue
		}
		commands = append(commands, wireCommand{
			Name:    command.Name,
			Aliases: append([]string(nil), command.Aliases...),
			Usage:   command.Usage,
			Summary: command.Summary,
		})
	}
	return commands
}

func (c *Console) lookupLocked(name string) (Command, bool) {
	name = normalizeName(name)
	if command, ok := c.commands[name]; ok {
		return command, true
	}
	if primary, ok := c.aliases[name]; ok {
		command, ok := c.commands[primary]
		return command, ok
	}
	return Command{}, false
}

type wireCommand struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	Usage   string   `json:"usage,omitempty"`
	Summary string   `json:"summary,omitempty"`
}

type wireMessage struct {
	Type        string        `json:"type"`
	Token       string        `json:"token,omitempty"`
	Interactive bool          `json:"interactive,omitempty"`
	Commands    []wireCommand `json:"commands,omitempty"`
	ID          int           `json:"id,omitempty"`
	Name        string        `json:"name,omitempty"`
	Args        []string      `json:"args,omitempty"`
	Text        string        `json:"text,omitempty"`
	Output      string        `json:"output,omitempty"`
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func randomToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func childEnv(token string) []string {
	env := os.Environ()
	clean := make([]string, 0, len(env)+1)
	for _, item := range env {
		if strings.HasPrefix(item, "TRICKY_CONSOLE_TOKEN=") {
			continue
		}
		clean = append(clean, item)
	}
	return append(clean, "TRICKY_CONSOLE_TOKEN="+token)
}

func writeScript() (string, func(), error) {
	file, err := os.CreateTemp("", "tricky-ssh-console-*.pl")
	if err != nil {
		return "", nil, err
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }

	if _, err := file.Write(consoleScript); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Chmod(0o700); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

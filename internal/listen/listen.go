// Package listen is `ribbon --listen`: a local socket that lets Claude (or a script) move the
// view, mark lines, read the files again, and add notes. `ribbon send` is the client.
//
// The socket is `.ribbon/ribbon.sock` at the top of the repository. Each request is one line
// of JSON, and each reply is one line of JSON:
//
//	{"command":"navigate","path":"src/a.rs","line":40}
//	{"command":"highlight","path":"src/a.rs","range":[40,52]}
//	{"command":"clear"}
//	{"command":"reload"}
//	{"command":"note","path":"src/a.rs","range":[40,52],"summary":"...","rationale":"...","author":"claude"}
//	{"command":"status"}
//	→ {"ok":true,...} or {"ok":false,"error":"..."}
//
// Lines are 1-based. `"side":"old"` means lines of the old version.
package listen

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"ribbon/internal/notes"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// replyTimeout is how long a client waits for the viewer, which can be busy (in the editor,
// for example).
const replyTimeout = 10 * time.Second

// Kind is the kind of a command.
type Kind int

const (
	// Navigate scrolls to a line, or to the file's title when there is no line.
	Navigate Kind = iota
	// Highlight marks lines (1-based, inclusive) and scrolls to them.
	Highlight
	// Clear removes the mark.
	Clear
	// Reload reads the files and the notes again.
	Reload
	// Note adds a note; with `status` "new" and author "review", a finding to fix or dismiss.
	Note
	// Status tells where the view is, and how many notes are open.
	Status
)

// Command is one command from a client. Only the fields of its kind are set: Path and
// OldSide for Navigate, Highlight and Note; Line (nil for none) for Navigate; Range for
// Highlight and Note; Summary, Rationale, Author and Status for Note.
type Command struct {
	Kind      Kind
	Path      string
	OldSide   bool
	Line      *int
	Range     [2]int
	Summary   string
	Rationale string
	Author    string
	Status    string
}

// Message is one request line as JSON.
type Message struct {
	Command   string  `json:"command"`
	Path      string  `json:"path,omitzero"`
	Side      string  `json:"side,omitzero"`
	Line      *int    `json:"line,omitzero"`
	Range     *[2]int `json:"range,omitzero"`
	Summary   string  `json:"summary,omitzero"`
	Rationale string  `json:"rationale,omitzero"`
	Author    string  `json:"author,omitzero"`
	Status    string  `json:"status,omitzero"`
}

// Reply is the answer to a request: "ok", then "error" or the command's own fields.
type Reply struct {
	OK     bool           `json:"ok"`
	Error  string         `json:"error,omitzero"`
	Fields jsontext.Value `json:",embed"`
}

// Request is a command from a client, and where to send the reply.
type Request struct {
	Command Command
	// Reply has room for one value, so sending never blocks.
	Reply chan<- Reply
	// After this the client has had its error; the viewer drops the request, so a client
	// that tries again does not get it done twice.
	Deadline time.Time
}

// Done is a reply with "ok": true and nothing else.
var Done = Reply{OK: true}

// Ok is a reply with "ok": true and the fields of a struct after it.
func Ok[T any](fields T) Reply {
	data, err := json.Marshal(fields)
	if err != nil {
		return Error(err.Error())
	}
	return Reply{OK: true, Fields: data}
}

// Error is a reply with "ok": false and the message.
func Error(message string) Reply {
	return Reply{Error: message}
}

// maxSocketPath: Unix socket paths must be shorter than this (104 bytes on macOS, 108 on
// Linux).
const maxSocketPath = 104

// SocketFile is `.ribbon/ribbon.sock` under `root`; when that path is too long for a socket,
// a short one in `/tmp` named after the folder, which the client finds the same way.
func SocketFile(root string) string {
	path := filepath.Join(root, ".ribbon", "ribbon.sock")
	if len(path) < maxSocketPath {
		return path
	}
	h := fnv.New64a()
	io.WriteString(h, root)
	return fmt.Sprintf("/tmp/ribbon-%d/%016x.sock", os.Getuid(), h.Sum64())
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// or is s, or def when s is blank.
func or(s, def string) string {
	if blank(s) {
		return def
	}
	return s
}

// rangeOf reads `"range": [a, b]`, or `"line": a` for one line.
func (m *Message) rangeOf() ([2]int, error) {
	switch {
	case m.Range != nil:
		if r := *m.Range; r[0] >= 1 && r[0] <= r[1] {
			return r, nil
		}
		return [2]int{}, errors.New("range must be [first, last] with 1-based line numbers")
	case m.Line != nil && *m.Line >= 1:
		return [2]int{*m.Line, *m.Line}, nil
	}
	return [2]int{}, errors.New(`needs "range": [first, last] or "line": N`)
}

// Parse reads one request line.
func Parse(line string) (Command, error) {
	var m Message
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return Command{}, fmt.Errorf("a request is one line of JSON: %w", err)
	}
	return Check(m)
}

// Check reads the command in a request.
func Check(m Message) (Command, error) {
	c := Command{Path: m.Path}
	if blank(m.Command) {
		return c, errors.New(`needs "command"`)
	}
	switch m.Side {
	case "", "new":
	case "old":
		c.OldSide = true
	default:
		return c, fmt.Errorf(`side must be "old" or "new", not %s`, strconv.Quote(m.Side))
	}
	needsPath := func() error {
		if blank(m.Path) {
			return errors.New(`needs "path"`)
		}
		return nil
	}
	var err error
	switch m.Command {
	case "navigate":
		c.Kind = Navigate
		if m.Line != nil && *m.Line < 1 {
			return c, errors.New("line must be a 1-based number")
		}
		c.Line = m.Line
		err = needsPath()
	case "highlight":
		c.Kind = Highlight
		if err = needsPath(); err == nil {
			c.Range, err = m.rangeOf()
		}
	case "clear":
		c.Kind = Clear
	case "reload":
		c.Kind = Reload
	case "status":
		c.Kind = Status
	case "note", "add note", "add-note", "finding":
		c.Kind = Note
		if err = needsPath(); err != nil {
			break
		}
		if c.Range, err = m.rangeOf(); err != nil {
			break
		}
		if blank(m.Summary) {
			return c, errors.New(`needs "summary"`)
		}
		author, status := "claude", ""
		if m.Command == "finding" {
			author, status = "review", "new"
		}
		c.Summary, c.Rationale = m.Summary, or(m.Rationale, "")
		c.Author, c.Status = or(m.Author, author), or(m.Status, status)
	default:
		return c, fmt.Errorf("unknown command %s (navigate, highlight, clear, reload, note, finding, status)", strconv.Quote(m.Command))
	}
	return c, err
}

// Listening removes the socket file when the viewer quits: call Close.
type Listening struct {
	path string
}

// Close removes the socket file.
func (l *Listening) Close() {
	os.Remove(l.path)
}

// Listen listens on `path`. A socket file left by a ribbon that is gone is replaced; a live
// one is an error, so two viewers don't fight over the commands.
func Listen(path string) (<-chan Request, *Listening, error) {
	if _, err := os.Stat(path); err == nil {
		if conn, err := net.Dial("unix", path); err == nil {
			conn.Close()
			return nil, nil, fmt.Errorf("another ribbon listens on %s already", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, nil, fmt.Errorf("cannot remove the old socket %s: %w", path, err)
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, nil, err
	}
	if filepath.Base(dir) == ".ribbon" {
		if err := notes.EnsureIgnored(dir); err != nil {
			return nil, nil, err
		}
	} else if strings.HasPrefix(dir+"/", "/tmp/") {
		// Only this user may connect.
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, nil, err
		}
	}
	if len(path) >= maxSocketPath {
		return nil, nil, fmt.Errorf("the socket path %s is too long for a Unix socket; use --listen=SHORTER-PATH", path)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot listen on %s: %w", path, err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	incoming := make(chan Request)
	requests := make(chan Request)
	go Queue(incoming, requests)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
			go serve(conn, incoming)
		}
	}()
	return requests, &Listening{path: path}, nil
}

// Queue passes items on in order without ever blocking the sender.
func Queue[T any](in <-chan T, out chan<- T) {
	var pending []T
	for {
		if len(pending) == 0 {
			pending = append(pending, <-in)
			continue
		}
		select {
		case r := <-in:
			pending = append(pending, r)
		case out <- pending[0]:
			pending = pending[1:]
		}
	}
}

// serve answers each line of one connection.
func serve(conn net.Conn, sender chan<- Request) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(nil, 1<<30)
	for scanner.Scan() {
		line := scanner.Text()
		if !utf8.ValidString(line) {
			return
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		var reply Reply
		command, problem := Parse(line)
		if problem != nil {
			reply = Error(problem.Error())
		} else {
			answer := make(chan Reply, 1)
			deadline := time.Now().Add(replyTimeout)
			sender <- Request{Command: command, Reply: answer, Deadline: deadline}
			select {
			case reply = <-answer:
			case <-time.After(replyTimeout):
				reply = Error("the viewer did not answer (is it in the editor?)")
			}
		}
		data, _ := json.Marshal(reply)
		if _, err := conn.Write(append(data, '\n')); err != nil {
			return
		}
	}
	// A read error, or a line over the limit, ends the connection.
	_ = scanner.Err()
}

// Send sends one request line and reads the reply.
func Send(path string, request Message) (Reply, error) {
	conn, err := net.Dial("unix", path)
	if err != nil {
		return Reply{}, fmt.Errorf("no ribbon listens on %s (start one with ribbon --listen): %w", path, err)
	}
	defer conn.Close()
	data, err := json.Marshal(request)
	if err != nil {
		return Reply{}, err
	}
	if _, err := conn.Write(append(data, '\n')); err != nil {
		return Reply{}, err
	}
	conn.SetReadDeadline(time.Now().Add(replyTimeout + time.Second))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && err != io.EOF {
		return Reply{}, fmt.Errorf("no reply from ribbon: %w", err)
	}
	var reply Reply
	if err := json.Unmarshal(line, &reply); err != nil {
		return Reply{}, fmt.Errorf("ribbon sent a reply that is not JSON: %w", err)
	}
	return reply, nil
}

package listen

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dsnet/try"
)

func TestParsesRequests(t *testing.T) {
	must := func(line string) Command {
		t.Helper()
		c, err := Parse(line)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		return c
	}
	if got := must(`{"command":"navigate","path":"a.rs","line":4}`); !reflect.DeepEqual(got, Command{Kind: Navigate, Path: "a.rs", Line: new(4)}) {
		t.Errorf("navigate = %+v", got)
	}
	if got := must(`{"command":"navigate","path":"a.rs","side":"old"}`); !reflect.DeepEqual(got, Command{Kind: Navigate, Path: "a.rs", OldSide: true}) {
		t.Errorf("navigate old = %+v", got)
	}
	if got := must(`{"command":"highlight","path":"a.rs","line":7}`); !reflect.DeepEqual(got, Command{Kind: Highlight, Path: "a.rs", Range: [2]int{7, 7}}) {
		t.Errorf("highlight = %+v", got)
	}
	finding := must(`{"command":"finding","path":"a.rs","range":[2,3],"summary":"s"}`)
	if finding.Kind != Note || finding.Author != "review" || finding.Status != "new" || finding.Range != [2]int{2, 3} {
		t.Errorf("finding = %+v", finding)
	}
	note := must(`{"command":"note","path":"a.rs","line":2,"summary":"s"}`)
	if note.Kind != Note || note.Author != "claude" || note.Status != "" {
		t.Errorf("note = %+v", note)
	}
	for _, bad := range []string{
		`{"command":"highlight","path":"a.rs","range":[3,2]}`,
		`{"command":"navigate","path":"a.rs","line":0}`,
		`{"command":"jump"}`,
		"navigate a.rs",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func kindName(k Kind) string {
	return [...]string{"Navigate", "Highlight", "Clear", "Reload", "Note", "Status"}[k]
}

func TestAnswersOverTheSocketAndReplacesAStaleOne(t *testing.T) {
	defer try.F(t.Fatal)
	// A short folder: socket paths are limited to about 100 bytes.
	dir := fmt.Sprintf("/tmp/ribbon-listen-%d", os.Getpid())
	os.RemoveAll(dir)
	path := SocketFile(dir)
	parent := filepath.Dir(path)
	try.E(os.MkdirAll(parent, 0o777))
	// A socket file nobody listens on.
	stale := try.E1(net.Listen("unix", path))
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	requests, guard := try.E2(Listen(path))
	if _, _, err := Listen(path); err == nil {
		t.Error("a second listener was allowed")
	}
	go func() {
		for request := range requests {
			request.Reply <- Ok(struct {
				Got string `json:"got"`
			}{kindName(request.Command.Kind)})
		}
	}()
	reply := try.E1(Send(path, Message{Command: "status"}))
	long := filepath.Join("/x", strings.Repeat("y", 120))
	if !strings.HasPrefix(SocketFile(long), "/tmp/") {
		t.Errorf("long socket file = %s", SocketFile(long))
	}
	if !reply.OK || string(reply.Fields) != `{"got":"Status"}` {
		t.Errorf("reply = %+v", reply)
	}
	nope := try.E1(Send(path, Message{Command: "nope"}))
	if nope.OK {
		t.Errorf("reply = %+v", nope)
	}
	guard.Close()
	if _, err := os.Stat(path); err == nil {
		t.Error("the socket file is still there")
	}
	os.RemoveAll(dir)
}

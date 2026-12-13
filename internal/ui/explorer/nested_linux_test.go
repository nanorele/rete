//go:build linux && !nox11

package explorer

import (
	"encoding/binary"
	"image"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rete/internal/browser/wlnest"

	"golang.org/x/sys/unix"
)

type copyClient struct {
	t      *testing.T
	conn   *net.UnixConn
	source uint32
}

func (c *copyClient) send(obj uint32, op uint16, args ...any) {
	buf := make([]byte, 8)
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			buf = binary.LittleEndian.AppendUint32(buf, v)
		case string:
			buf = binary.LittleEndian.AppendUint32(buf, uint32(len(v)+1))
			buf = append(buf, v...)
			buf = append(buf, 0)
			for len(buf)%4 != 0 {
				buf = append(buf, 0)
			}
		}
	}
	binary.LittleEndian.PutUint32(buf, obj)
	binary.LittleEndian.PutUint16(buf[4:], op)
	binary.LittleEndian.PutUint16(buf[6:], uint16(len(buf)))
	if _, err := c.conn.Write(buf); err != nil {
		c.t.Fatal(err)
	}
}

func (c *copyClient) copyText(text string) {
	const registry, seat, manager, device = 2, 3, 4, 5
	if c.source == 0 {
		c.source = device
		c.send(1, 1, uint32(registry))
		c.send(registry, 0, uint32(5), "wl_seat", uint32(5), uint32(seat))
		c.send(registry, 0, uint32(6), "wl_data_device_manager", uint32(3), uint32(manager))
		c.send(manager, 1, uint32(device), uint32(seat))
	}
	c.source++
	c.send(manager, 0, c.source)
	c.send(c.source, 0, "text/plain")
	c.send(device, 1, c.source, uint32(1))
	buf := make([]byte, 4096)
	oob := make([]byte, unix.CmsgSpace(4*8))
	deadline := time.Now().Add(3 * time.Second)
	for {
		_ = c.conn.SetReadDeadline(deadline)
		_, oobn, _, _, err := c.conn.ReadMsgUnix(buf, oob)
		if err != nil {
			c.t.Fatalf("the copy was not asked for: %v", err)
		}
		if oobn == 0 {
			continue
		}
		msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
		if err != nil || len(msgs) == 0 {
			continue
		}
		fds, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(fds) == 0 {
			continue
		}
		_, _ = unix.Write(fds[0], []byte(text))
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return
	}
}

func nestedServer(t *testing.T) (*wlnest.Server, *copyClient) {
	t.Helper()
	srv, err := wlnest.Listen(image.Pt(320, 240))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	path := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), srv.Display())
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return srv, &copyClient{t: t, conn: conn}
}

func TestCopyInAPageThatIsNotShownStaysOutOfTheClipboard(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	wlnest.Logf = t.Logf
	t.Cleanup(func() { wlnest.Logf = func(string, ...any) {} })
	first, firstClient := nestedServer(t)
	second, secondClient := nestedServer(t)
	s := &Section{}
	n := s.nestedFor(first)
	firstClient.copyText("shown page")
	select {
	case got := <-n.copied:
		if got != "shown page" {
			t.Fatalf("copied %q from the page on display", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a copy in the page on display did not arrive")
	}
	if s.nestedFor(second) != n {
		t.Fatal("the section changed its nested state")
	}
	firstClient.copyText("hidden page")
	secondClient.copyText("page on display now")
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-n.copied:
			if got == "hidden page" {
				t.Fatal("a copy made in a page that is not shown reached the clipboard")
			}
			if got == "page on display now" {
				select {
				case extra := <-n.copied:
					t.Fatalf("unexpected copy %q", extra)
				case <-time.After(300 * time.Millisecond):
				}
				return
			}
		case <-deadline:
			t.Fatal("a copy in the page on display did not arrive")
		}
	}
}

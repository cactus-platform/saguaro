package output

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var term bytes.Buffer
		p := NewProgress(&term, false, func() int { return 80 })
		out, errs := p.Over(&term, true), p.Over(&term, false)
		drew := func() string {
			synctest.Wait()
			p.mu.Lock()
			defer p.mu.Unlock()
			s := term.String()
			term.Reset()
			return s
		}

		p.Start("reading")
		time.Sleep(150 * time.Millisecond)
		p.Stop()
		time.Sleep(time.Second)
		if s := drew(); s != "" {
			t.Errorf("a fast command flickers: %q", s)
		}

		p.Start("uploading")
		p.Bytes(1<<20, 2<<20)
		time.Sleep(1050 * time.Millisecond)
		if s := drew(); !strings.Contains(s, "uploading #") || !strings.Contains(s, "1.0 MiB of 2.0 MiB, ") {
			t.Errorf("%q", s)
		}
		p.Bytes(2<<20, 2<<20)
		time.Sleep(time.Second)
		if s := drew(); !strings.Contains(s, "waiting for the platform 2s") {
			t.Errorf("%q", s)
		}
		errs.Write([]byte("note\n"))
		if s := drew(); s != "\r\x1b[Knote\n" {
			t.Errorf("the line is in the way of a note: %q", s)
		}
		time.Sleep(time.Second)
		if s := drew(); !strings.Contains(s, "waiting") {
			t.Errorf("it comes back after a note: %q", s)
		}
		out.Write([]byte("result\n"))
		time.Sleep(time.Second)
		if s := drew(); s != "\r\x1b[Kresult\n" {
			t.Errorf("it comes back after a result: %q", s)
		}
	})
	var none *Progress
	none.Start("x")
	none.Bytes(1, 2)
	none.Stop()
}

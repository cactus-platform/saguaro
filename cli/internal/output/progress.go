package output

import (
	"fmt"
	"io"
	"sync"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Progress shows what is going on in the last line of a terminal. A nil Progress
// shows nothing.
type Progress struct {
	w     io.Writer
	color bool
	width func() int

	mu      sync.Mutex
	what    string
	sent    int64
	total   int64
	from    time.Time // of the task
	quiet   time.Time // nothing is drawn before this
	drawn   bool
	running bool
	done    chan struct{}
}

const (
	// calm is how long something takes before it is shown, so that fast commands do not flicker.
	calm  = 200 * time.Millisecond
	frame = 100 * time.Millisecond
)

// NewProgress draws on w, a terminal with this width.
func NewProgress(w io.Writer, color bool, width func() int) *Progress {
	return &Progress{w: w, color: color, width: width}
}

// Start shows a spinner with what and the elapsed time, until Stop or another Start.
func (p *Progress) Start(what string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.what, p.sent, p.total, p.from = what, 0, 0, now
	if !p.drawn {
		p.quiet = now.Add(calm)
	}
	if !p.running {
		p.running, p.done = true, make(chan struct{})
		go p.loop(p.done)
	}
}

// Bytes turns the spinner into a bar, and back into a spinner when all is sent.
func (p *Progress) Bytes(sent, total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent, p.total = sent, total
}

// Stop removes the line.
func (p *Progress) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop()
}

func (p *Progress) stop() {
	p.clear()
	if p.running {
		p.running = false
		close(p.done)
	}
}

func (p *Progress) clear() {
	if p.drawn {
		io.WriteString(p.w, "\r\x1b[K")
		p.drawn = false
	}
}

func (p *Progress) loop(done chan struct{}) {
	t := time.NewTicker(frame)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			p.mu.Lock()
			if p.running && p.done == done && !now.Before(p.quiet) {
				io.WriteString(p.w, "\r"+ansi.Truncate(p.line(now), max(p.width()-1, 10), "…")+"\x1b[K")
				p.drawn = true
			}
			p.mu.Unlock()
		}
	}
}

func (p *Progress) line(now time.Time) string {
	took := now.Sub(p.from)
	if p.total > 0 && p.sent < p.total {
		bar := progress.New(progress.WithWidth(30))
		if !p.color {
			bar = progress.New(progress.WithWidth(30), progress.WithColors(lipgloss.NoColor{}), progress.WithFillCharacters('#', '.'))
			bar.EmptyColor = lipgloss.NoColor{}
		}
		speed := ""
		if s := took.Seconds(); s > 0 {
			speed = ", " + Bytes(int64(float64(p.sent)/s)) + "/s"
		}
		view := bar.ViewAs(float64(p.sent) / float64(p.total))
		if !p.color {
			view = ansi.Strip(view)
		}
		return fmt.Sprintf("%s %s  %s of %s%s", p.what, view, Bytes(p.sent), Bytes(p.total), speed)
	}
	what := p.what
	if p.total > 0 {
		what = "waiting for the platform"
	}
	frames := spinner.Line.Frames
	return fmt.Sprintf("%s %s %s", frames[int(took/frame)%len(frames)], what, took.Truncate(time.Second))
}

// Over returns a writer to the same terminal as the line, which makes room before
// it writes. With last, the line does not come back: the results begin.
func (p *Progress) Over(w io.Writer, last bool) io.Writer { return over{p, w, last} }

type over struct {
	p    *Progress
	w    io.Writer
	last bool
}

func (o over) Write(b []byte) (int, error) {
	o.p.mu.Lock()
	defer o.p.mu.Unlock()
	if o.last {
		o.p.stop()
	} else {
		o.p.clear()
		o.p.quiet = time.Now().Add(calm)
	}
	return o.w.Write(b)
}

// Bytes writes a size for people.
func Bytes(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

package dashboard

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// timelineServer answers the timeline route with whatever page the test last set, so one test can try many server answers.
type timelineServer struct {
	mu       sync.Mutex
	page     Page
	fail     bool
	answered func()
	requests atomic.Int32
}

func (f *timelineServer) set(page Page, fail bool, answered func()) {
	f.mu.Lock()
	f.page, f.fail, f.answered = page, fail, answered
	f.mu.Unlock()
}

func (f *timelineServer) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/admin/sessions":
		reply(w, roster())
	case strings.HasSuffix(r.URL.Path, "/timeline"):
		f.requests.Add(1)
		f.mu.Lock()
		page, fail, answered := f.page, f.fail, f.answered
		f.mu.Unlock()
		if fail {
			http.Error(w, "temporary failure", http.StatusInternalServerError)
			return
		}
		if answered != nil {
			answered()
		}
		reply(w, page)
	default:
		http.NotFound(w, r)
	}
}

func timelineEvent(id int64) Item {
	return Item{ID: fmt.Sprintf("event:%d", id), Kind: "event", At: at, Event: &Event{ID: id, Type: "focus_lost", Screenshots: []Screenshot{{ID: 7, EventID: id}}}}
}

func timelineVersion() Item {
	return Item{ID: "answer_version:12", Kind: "answer_version", At: at, Version: &Version{ID: 12, Sequence: 3, Answers: map[string]string{}}}
}

// A selection Timeline cannot ask for is refused without a request.
func TestTimelineRefusesAnInvalidSelection(t *testing.T) {
	fake := &timelineServer{}
	s, _ := start(t, fake.handler)
	for _, c := range []struct{ id, cursor string }{{"not-a-session", ""}, {sessionID, strings.Repeat("c", 1025)}} {
		if _, err := s.Timeline(c.id, c.cursor); err == nil || err.Error() != "Invalid history selection." {
			t.Errorf("Timeline(%q, %d bytes) = %v", c.id, len(c.cursor), err)
		}
	}
	if fake.requests.Load() != 0 {
		t.Fatalf("requests = %d", fake.requests.Load())
	}
}

// A page the server should not have sent is refused whole: a review window never shows part of a history.
func TestTimelineRefusesAnInvalidPage(t *testing.T) {
	fake := &timelineServer{}
	s, _ := start(t, fake.handler)
	empty, long := "", strings.Repeat("n", 1025)
	cases := []struct {
		name   string
		change func(*Page)
		want   string
	}{
		{"no server time", func(p *Page) { p.ServerTime = time.Time{} }, "Invalid timeline response."},
		{"another session", func(p *Page) { p.Session.ID = otherExam }, "Invalid timeline response."},
		{"no item list", func(p *Page) { p.Items = nil }, "Invalid timeline response."},
		{"an empty cursor", func(p *Page) { p.Next = &empty }, "Invalid timeline response."},
		{"a long cursor", func(p *Page) { p.Next = &long }, "Invalid timeline response."},
		{"a session without an account", func(p *Page) { p.Session.Account = "" }, "Invalid server session summary."},
		{"a session in an unknown state", func(p *Page) { p.Session.Status = "paused" }, "Invalid server session summary."},
		{"a session without an exam", func(p *Page) { p.Session.ExamID = "" }, "Invalid server session summary."},
		{"a repeated item", func(p *Page) { p.Items = []Item{timelineEvent(1), timelineEvent(1)} }, "Invalid timeline identity or time."},
		{"an item without a time", func(p *Page) { p.Items[0].At = time.Time{} }, "Invalid timeline identity or time."},
		{"an event item without its event", func(p *Page) { p.Items[0].Event = nil }, "Invalid event response."},
		{"an event item with a version", func(p *Page) { p.Items[0].Version = timelineVersion().Version }, "Invalid event response."},
		{"an event without an ID", func(p *Page) { p.Items[0].Event.ID = 0 }, "Invalid event response."},
		{"a picture of another event", func(p *Page) { p.Items[0].Event.Screenshots[0].EventID = 2 }, "Image does not match its originating event."},
		{"a picture without an ID", func(p *Page) { p.Items[0].Event.Screenshots[0].ID = 0 }, "Image does not match its originating event."},
		{"a version item without its version", func(p *Page) { p.Items[1].Version = nil }, "Invalid answer-version response."},
		{"a version item with an event", func(p *Page) { p.Items[1].Event = &Event{ID: 4} }, "Invalid answer-version response."},
		{"a version without an ID", func(p *Page) { p.Items[1].Version.ID = 0 }, "Invalid answer-version response."},
		{"a version without a sequence", func(p *Page) { p.Items[1].Version.Sequence = 0 }, "Invalid answer-version response."},
		{"a version without answers", func(p *Page) { p.Items[1].Version.Answers = nil }, "Invalid answer-version response."},
		{"an unknown item", func(p *Page) { p.Items[1].Kind = "note" }, "Unknown timeline item."},
	}
	for _, c := range cases {
		page := Page{ServerTime: at, Session: row(), Items: []Item{timelineEvent(1), timelineVersion()}}
		c.change(&page)
		fake.set(page, false, nil)
		if got, err := s.Timeline(sessionID, ""); err == nil || err.Error() != c.want || got.Items != nil {
			t.Errorf("%s: %+v, %v; want %q", c.name, got, err, c.want)
		}
	}
	next := "page 2"
	fake.set(Page{ServerTime: at, Session: row(), Items: []Item{timelineEvent(1), timelineVersion()}, Next: &next}, false, nil)
	if got, err := s.Timeline(sessionID, ""); err != nil || len(got.Items) != 2 || got.Next == nil || *got.Next != next {
		t.Fatalf("a valid page: %+v, %v", got, err)
	}
}

// A failed request is an error, and an answer that arrives after the connection changed is discarded.
func TestTimelineDiscardsAFailureAndAnAnswerFromAnOldConnection(t *testing.T) {
	fake := &timelineServer{}
	s, _ := start(t, fake.handler)
	page := Page{ServerTime: at, Session: row(), Items: []Item{timelineEvent(1)}}
	fake.set(page, true, nil)
	if got, err := s.Timeline(sessionID, ""); err == nil || got.Items != nil {
		t.Fatalf("a failed request: %+v, %v", got, err)
	}
	fake.set(page, false, func() {
		s.mu.Lock()
		s.link++
		s.mu.Unlock()
	})
	if got, err := s.Timeline(sessionID, ""); err == nil || err.Error() != "The server connection changed; response discarded." || got.Items != nil {
		t.Fatalf("an answer from an old connection: %+v, %v", got, err)
	}
}

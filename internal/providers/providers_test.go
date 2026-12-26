package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSplitThread(t *testing.T) {
	got := SplitThread("1/ one\n\n2/ two\n  \n3/ three")
	if !reflect.DeepEqual(got, []string{"1/ one", "2/ two", "3/ three"}) {
		t.Fatalf("thread = %q", got)
	}
	if got := SplitThread("A single post.\n\nWith two paragraphs."); len(got) != 1 {
		t.Fatalf("a non-numbered post must stay one post, got %q", got)
	}
}

func TestXLengthCountsURLsAs23(t *testing.T) {
	s := "see " + "https://example.com/" + strings.Repeat("a", 100)
	if n := XLength(s); n != 4+23 {
		t.Fatalf("XLength = %d", n)
	}
}

// Nothing of a thread may go live when a later part is too long, also for a thread stored earlier.
func TestThreadWithAPartTooLongForXPostsNothing(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(201)
		w.Write([]byte(`{"data":{"id":"t1"}}`))
	}))
	defer srv.Close()
	x := &X{ConsumerKey: "ck", ConsumerSecret: "cs", APIBase: srv.URL, HTTP: srv.Client()}
	_, err := x.PostThread(context.Background(), "t", "s", []string{"1/ a", strings.Repeat("あ", 141)}, nil, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnsupportedFormat || e.Retryable() || e.OutcomeUnknown {
		t.Fatalf("want unsupported_format, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("X was called %d times", calls)
	}
}

func TestLinkedInCommentaryEscaping(t *testing.T) {
	cases := map[string]string{
		"Hello (world) #launch":        `Hello \(world\) {hashtag|\#|launch}`,
		"email me@x.com":               `email me\@x.com`,
		"see https://a.io/x_(y) now":   `see https://a.io/x\_\(y\) now`,
		"C# is not a tag, nor is #123": `C\# is not a tag, nor is \#123`,
	}
	for in, want := range cases {
		if got := EncodeLinkedInCommentary(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

// A part that is live but whose id could not be saved must not look retryable: the retry would
// resume from the last saved id and post that part again.
func TestThreadPartThatCannotBeRecordedIsNotRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(201)
		w.Write([]byte(`{"data":{"id":"t1"}}`))
	}))
	defer srv.Close()
	x := &X{ConsumerKey: "ck", ConsumerSecret: "cs", APIBase: srv.URL, HTTP: srv.Client()}
	_, err := x.PostThread(context.Background(), "t", "s", []string{"1/ a", "2/ b"}, nil, func([]string) error { return errors.New("disk full") })
	var e *Error
	if !errors.As(err, &e) || !e.OutcomeUnknown {
		t.Fatalf("want an unknown outcome, got %v", err)
	}
}

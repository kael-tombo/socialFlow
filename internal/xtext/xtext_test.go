package xtext

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The expected lengths were recorded from X's own package by scripts/xlength/golden.cjs.
func TestLengthMatchesX(t *testing.T) {
	raw, err := os.ReadFile("testdata/lengths.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string
		Text   string
		Length int
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		if got := Length(c.Text); got != c.Length {
			t.Errorf("%s: %+q counts as %d, X says %d", c.Name, c.Text, got, c.Length)
		}
	}
}

// The largest body the API accepts must not keep it busy.
func TestLengthOfHostileTextIsQuick(t *testing.T) {
	for _, part := range []string{"é", "é.", "1.é", " a.co", "a.", "a.a.あ.com", "e\u0301\u0323"} {
		start := time.Now()
		if n := Length(strings.Repeat(part, 256<<10/len(part))); n <= 280 {
			t.Errorf("%q repeated counts as %d", part, n)
		}
		if n := Length(strings.Repeat(part, 45_000/len([]rune(part)))); n <= 280 {
			t.Errorf("%q repeated within the link limit counts as %d", part, n)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%q took %v", part, d)
		}
	}
}

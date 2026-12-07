package search

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The input rules need no index: they are refused before anything is searched.
func TestAnEmptyOrHugeQueryIsRefusedBeforeAnythingIsSearched(t *testing.T) {
	s := &Service{}
	if _, err := s.Search(context.Background(), 1, "   ", 10); !errors.Is(err, ErrEmptyQuery) {
		t.Fatalf("a blank query: %v", err)
	}
	if _, err := s.Search(context.Background(), 1, strings.Repeat("a", MaxQueryBytes+1), 10); err == nil {
		t.Fatal("a query over the limit was accepted")
	}
}

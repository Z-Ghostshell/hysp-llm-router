package accounts

import (
	"context"
	"testing"
)

func TestUpdateServiceKey_requiresFields(t *testing.T) {
	s := &Store{}
	_, _, err := s.UpdateServiceKey(context.Background(), "acct", 1, nil, nil)
	if err == nil || err.Error() != "no fields to update" {
		t.Fatalf("want no fields to update, got %v", err)
	}
}

func TestUpdateServiceKey_requiresLabelWhenSet(t *testing.T) {
	empty := "   "
	s := &Store{}
	_, _, err := s.UpdateServiceKey(context.Background(), "acct", 1, &empty, nil)
	if err == nil || err.Error() != "label is required" {
		t.Fatalf("want label is required, got %v", err)
	}
}

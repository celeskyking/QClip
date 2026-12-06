package model

import "testing"

func TestPrincipalScopes(t *testing.T) {
	readOnly := Principal{Scopes: []string{"read:self"}}
	if !readOnly.CanRead() {
		t.Fatal("read:self should allow reads")
	}
	if readOnly.CanWrite() {
		t.Fatal("read:self must not allow writes")
	}

	full := Principal{Scopes: []string{"read:self", "write:self"}}
	if !full.CanRead() || !full.CanWrite() {
		t.Fatal("read+write should allow both")
	}

	if (Principal{}).CanWrite() {
		t.Fatal("empty scopes must not allow writes")
	}
}

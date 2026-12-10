// SPDX-License-Identifier: AGPL-3.0-or-later
package apikeys

import (
	"strings"
	"testing"
)

func TestGeneratedKeysSplitAndVerify(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		gen := Generate()
		if !strings.HasPrefix(gen.Full, "sgs_") || len(gen.Full) != 4+12+1+32 || len(gen.Hash) != 64 {
			t.Fatal("shape", gen.Full)
		}
		prefix, ok := Split(gen.Full)
		if !ok || prefix != gen.Prefix || !Verify(gen.Full, gen.Hash) || !Bearer.Shape(gen.Full) {
			t.Fatal("round trip", gen.Full)
		}
		if seen[gen.Full] || seen[gen.Prefix] {
			t.Fatal("duplicate")
		}
		seen[gen.Full], seen[gen.Prefix] = true, true
	}
}

func TestMalformedKeysAreRefusedOnShape(t *testing.T) {
	valid := Generate()
	for _, key := range []string{
		"", "sgs", "sgs__", "sgs_abc_def", valid.Full + "_x", valid.Full[:len(valid.Full)-1],
		strings.Replace(valid.Full, "sgs_", "imv_", 1), strings.ToUpper(valid.Full), " " + valid.Full,
		strings.Replace(valid.Full, "_", "-", -1), valid.Full + "\n",
	} {
		if _, ok := Split(key); ok || Bearer.Shape(key) {
			t.Errorf("%q accepted", key)
		}
	}
	other := Generate()
	if Verify(other.Full, valid.Hash) || Verify("", valid.Hash) || Verify(valid.Full, "") {
		t.Fatal("verified a different key")
	}
}

// Changing the hash or the scheme would orphan every key already issued.
func TestKeyHashIsStable(t *testing.T) {
	const key = "sgs_0a1b2c3d4e5f_0123456789abcdefghijklmnopqrstuv"
	if prefix, ok := Split(key); !ok || prefix != "0a1b2c3d4e5f" {
		t.Fatal(prefix, ok)
	}
	if !Verify(key, "a5652b5874118aa3f9bc7c314db2a7aa84b629dcd1bfeb4c74b085ebc9cd5f37") {
		t.Fatal("hash changed")
	}
}

func TestScopesDefaultToNothing(t *testing.T) {
	if names := Scopes.All().Names(); len(names) != 1 || names[0] != ScopeRead {
		t.Fatal(names)
	}
	if !Scopes.None().Empty() {
		t.Fatal("none holds a scope")
	}
	if _, err := Scopes.Parse(""); err == nil {
		t.Fatal("an empty stored list parsed")
	}
}

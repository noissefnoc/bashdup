package discover

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverExtensionsShebangAndExcludes(t *testing.T) {
	dir := t.TempDir()

	write := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("a.sh", []byte("echo hello\n"))
	write("b.bash", []byte("echo bash\n"))
	write("bin/tool", []byte("#!/usr/bin/env bash\necho tool\n"))
	write("bin/posix_tool", []byte("#!/bin/sh\necho posix\n"))
	write("bin/env_s", []byte("#!/usr/bin/env -S bash -eu\necho envs\n"))
	write("bin/py_script", []byte("#!/usr/bin/env python3\nprint('hi')\n"))
	write("fake.sh", []byte("#!/usr/bin/env python3\nprint('not shell')\n"))
	write("binary.sh", []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01})
	write("notes.txt", []byte("just text\n"))
	write("test.bats", []byte("@test 'ok' { true; }\n"))
	write(".git/hooks/pre-commit.sh", []byte("#!/bin/sh\necho hook\n"))
	write("node_modules/pkg/run.sh", []byte("#!/bin/sh\necho nm\n"))
	write("generated/out.sh", []byte("#!/bin/sh\necho gen\n"))
	write("sub/deep/skip.sh", []byte("#!/bin/sh\necho skip\n"))

	got, err := Discover([]string{dir}, Options{
		Variant:  "bash",
		Excludes: []string{"generated/**", "**/skip.sh"},
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}

	want := []string{
		filepath.Join(dir, "a.sh"),
		filepath.Join(dir, "b.bash"),
		filepath.Join(dir, "bin/env_s"),
		filepath.Join(dir, "bin/posix_tool"),
		filepath.Join(dir, "bin/tool"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Discover mismatch:\ngot:  %v\nwant: %v", got, want)
	}

	// Bats variant should include .bats files.
	gotBats, err := Discover([]string{dir}, Options{
		Variant:  "bats",
		Excludes: []string{"generated/**", "**/skip.sh"},
	})
	if err != nil {
		t.Fatalf("Discover bats error: %v", err)
	}
	wantBats := append(append([]string{}, want...), filepath.Join(dir, "test.bats"))
	if !reflect.DeepEqual(gotBats, wantBats) {
		t.Fatalf("Discover bats mismatch:\ngot:  %v\nwant: %v", gotBats, wantBats)
	}
}

func TestDiscoverExplicitFile(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "myscript.custom")
	if err := os.WriteFile(custom, []byte("echo custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Discover([]string{custom}, Options{Variant: "bash"})
	if err != nil {
		t.Fatalf("Discover explicit file error: %v", err)
	}
	if !reflect.DeepEqual(got, []string{custom}) {
		t.Fatalf("got %v, want [%s]", got, custom)
	}
}

func TestParseShebangInterpreter(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"#!/bin/bash", "bash"},
		{"#! /bin/sh -e", "sh"},
		{"#!/usr/bin/env bash", "bash"},
		{"#!/usr/bin/env -S FOO=1 bash -eu", "bash"},
		{"#!/usr/bin/env python3", "python3"},
		{"#!", ""},
	}
	for _, tc := range cases {
		if got := parseShebangInterpreter(tc.line); got != tc.want {
			t.Errorf("parseShebangInterpreter(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}
